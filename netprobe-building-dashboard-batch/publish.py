#!/usr/bin/env python3
"""
CQU NetProbe Grafana Dashboard 批量同步 + External Share 工具

功能：
  1. 从 buildings.yaml 生成楼栋 Dashboard
  2. 使用 Grafana Kubernetes-style Dashboard API 创建/更新 Dashboard
  3. 可把所有 Dashboard 放到指定 Folder
  4. 可批量创建/恢复 "Share externally -> Anyone with the link"
  5. 输出 public-links.json / public-links.csv
  6. 支持 --list-folders 查询 Folder UID

默认读取脚本同目录的 .env。
系统环境变量优先于 .env。
"""

from __future__ import annotations

from pathlib import Path
import argparse
import csv
import json
import os
import re
import ssl
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parent
DIST = ROOT / "dist"
GENERATE = ROOT / "generate.py"
ENV_FILE = ROOT / ".env"
PUBLIC_LINKS_JSON = ROOT / "public-links.json"
PUBLIC_LINKS_CSV = ROOT / "public-links.csv"


def load_dotenv(path: Path) -> None:
    if not path.exists():
        return

    for lineno, raw_line in enumerate(
        path.read_text(encoding="utf-8").splitlines(),
        start=1,
    ):
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue

        if line.startswith("export "):
            line = line[7:].lstrip()

        if "=" not in line:
            raise ValueError(f"{path.name}:{lineno}: 缺少 '='")

        key, value = line.split("=", 1)
        key = key.strip()
        value = value.strip()

        if not re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", key):
            raise ValueError(
                f"{path.name}:{lineno}: 非法变量名 {key!r}"
            )

        if (
            len(value) >= 2
            and value[0] == value[-1]
            and value[0] in {"'", '"'}
        ):
            quote = value[0]
            value = value[1:-1]
            if quote == '"':
                value = (
                    value.replace(r"\n", "\n")
                    .replace(r"\t", "\t")
                    .replace(r"\\", "\\")
                    .replace(r'\"', '"')
                )
        else:
            value = re.sub(r"\s+#.*$", "", value).rstrip()

        # 父进程 / CI 环境变量优先。
        os.environ.setdefault(key, value)


try:
    load_dotenv(ENV_FILE)
except Exception as e:
    print(f"读取 {ENV_FILE} 失败：{e}", file=sys.stderr)
    raise SystemExit(2)


def env_bool(name: str, default: bool = False) -> bool:
    raw = os.getenv(name)
    if raw is None or raw.strip() == "":
        return default
    return raw.strip().lower() in {"1", "true", "yes", "on"}


GRAFANA_URL = os.getenv("GRAFANA_URL", "").rstrip("/")
GRAFANA_PUBLIC_URL = os.getenv(
    "GRAFANA_PUBLIC_URL",
    GRAFANA_URL,
).rstrip("/")
GRAFANA_TOKEN = os.getenv("GRAFANA_TOKEN", "")
GRAFANA_NAMESPACE = (
    os.getenv("GRAFANA_NAMESPACE", "default").strip()
    or "default"
)
GRAFANA_FOLDER_UID = os.getenv(
    "GRAFANA_FOLDER_UID",
    "",
).strip()

VERIFY_TLS = env_bool("GRAFANA_VERIFY_TLS", True)

SHARE_EXTERNAL = env_bool(
    "GRAFANA_SHARE_EXTERNAL",
    False,
)
SHARE_TIME_RANGE = env_bool(
    "GRAFANA_SHARE_TIME_RANGE",
    True,
)
SHARE_ANNOTATIONS = env_bool(
    "GRAFANA_SHARE_ANNOTATIONS",
    False,
)


def parse_args():
    p = argparse.ArgumentParser(
        description="批量同步 NetProbe 楼栋 Dashboard，并可生成 External Share"
    )
    p.add_argument(
        "--dry-run",
        action="store_true",
        help="仅做本地检查，不向 Grafana 写入",
    )
    p.add_argument(
        "--only",
        nargs="+",
        metavar="BUILDING_ID",
        help="只处理指定楼栋，例如 --only zy05 sy03",
    )
    p.add_argument(
        "--no-generate",
        action="store_true",
        help="不重新运行 generate.py",
    )
    p.add_argument(
        "--list-folders",
        action="store_true",
        help="列出当前 Grafana namespace 的 Folder 标题和 UID，然后退出",
    )

    share_group = p.add_mutually_exclusive_group()
    share_group.add_argument(
        "--share",
        action="store_true",
        help="本次强制创建/恢复 External Share",
    )
    share_group.add_argument(
        "--no-share",
        action="store_true",
        help="本次不处理 External Share",
    )
    return p.parse_args()


def require_config(args):
    if args.dry_run and not args.list_folders:
        if not GRAFANA_URL:
            print(
                "提示：未设置 GRAFANA_URL；dry-run 只做本地检查。",
                file=sys.stderr,
            )
        return

    missing = []
    if not GRAFANA_URL:
        missing.append("GRAFANA_URL")
    if not GRAFANA_TOKEN:
        missing.append("GRAFANA_TOKEN")

    if missing:
        print(
            "缺少配置：" + ", ".join(missing),
            file=sys.stderr,
        )
        print(
            "请在脚本同目录 .env 中填写。",
            file=sys.stderr,
        )
        raise SystemExit(2)


def ssl_context():
    if not GRAFANA_URL.startswith("https://"):
        return None
    if VERIFY_TLS:
        return ssl.create_default_context()
    return ssl._create_unverified_context()


SSL_CONTEXT = None


def http_json(
    method: str,
    path: str,
    body=None,
    timeout: int = 30,
):
    url = GRAFANA_URL + path
    data = None

    headers = {
        "Accept": "application/json",
        "Authorization": f"Bearer {GRAFANA_TOKEN}",
        "User-Agent": "cqu-netprobe-dashboard-sync/2.0",
    }

    if body is not None:
        data = json.dumps(
            body,
            ensure_ascii=False,
        ).encode("utf-8")
        headers["Content-Type"] = "application/json"

    req = urllib.request.Request(
        url,
        data=data,
        headers=headers,
        method=method,
    )

    try:
        with urllib.request.urlopen(
            req,
            context=SSL_CONTEXT,
            timeout=timeout,
        ) as resp:
            raw = resp.read().decode(
                "utf-8",
                errors="replace",
            )
            payload = (
                json.loads(raw)
                if raw.strip()
                else {}
            )
            return resp.status, payload

    except urllib.error.HTTPError as e:
        raw = e.read().decode(
            "utf-8",
            errors="replace",
        )
        try:
            payload = (
                json.loads(raw)
                if raw.strip()
                else {}
            )
        except json.JSONDecodeError:
            payload = {"raw": raw}
        return e.code, payload

    except urllib.error.URLError as e:
        raise RuntimeError(
            f"无法连接 Grafana：{e}"
        ) from e


def api_version_from_resource(resource: dict) -> str:
    api_version = str(
        resource.get("apiVersion", "")
    ).strip()

    prefix = "dashboard.grafana.app/"
    if not api_version.startswith(prefix):
        raise ValueError(
            f"不支持的 apiVersion：{api_version!r}"
        )

    version = api_version[len(prefix):]
    if not version:
        raise ValueError(
            f"无法解析 apiVersion：{api_version!r}"
        )
    return version


def clean_resource(resource: dict) -> dict:
    if resource.get("kind") != "Dashboard":
        raise ValueError(
            f"kind 必须是 Dashboard，实际为 "
            f"{resource.get('kind')!r}"
        )

    metadata = dict(
        resource.get("metadata") or {}
    )
    name = str(
        metadata.get("name", "")
    ).strip()

    if not name:
        raise ValueError(
            "metadata.name 不能为空"
        )

    clean_meta = {
        "name": name,
        "namespace": GRAFANA_NAMESPACE,
    }

    labels = dict(
        metadata.get("labels") or {}
    )
    for key in list(labels):
        if key.startswith(
            "grafana.app/deprecated"
        ):
            labels.pop(key, None)
    if labels:
        clean_meta["labels"] = labels

    annotations = dict(
        metadata.get("annotations") or {}
    )

    # 删除 Grafana 服务端生成的元数据。
    generated_annotation_keys = {
        "grafana.app/createdBy",
        "grafana.app/updatedBy",
        "grafana.app/updatedTimestamp",
    }
    for key in list(annotations):
        if key in generated_annotation_keys:
            annotations.pop(key, None)

    if GRAFANA_FOLDER_UID:
        # 这里要求 Folder API 中的 metadata.name。
        annotations[
            "grafana.app/folder"
        ] = GRAFANA_FOLDER_UID
    else:
        # 若模板历史上带了 folder，避免在未配置时误放。
        annotations.pop(
            "grafana.app/folder",
            None,
        )

    if annotations:
        clean_meta["annotations"] = annotations

    return {
        "apiVersion": resource["apiVersion"],
        "kind": "Dashboard",
        "metadata": clean_meta,
        "spec": resource["spec"],
    }


def resource_paths(resource: dict):
    version = api_version_from_resource(
        resource
    )
    name = resource["metadata"]["name"]

    ns = urllib.parse.quote(
        GRAFANA_NAMESPACE,
        safe="",
    )
    quoted_name = urllib.parse.quote(
        name,
        safe="",
    )

    collection = (
        f"/apis/dashboard.grafana.app/{version}"
        f"/namespaces/{ns}/dashboards"
    )
    item = (
        f"{collection}/{quoted_name}"
    )
    return version, collection, item


def generate():
    if not GENERATE.exists():
        raise FileNotFoundError(
            f"找不到 {GENERATE}"
        )

    subprocess.run(
        [sys.executable, str(GENERATE)],
        check=True,
    )


def load_dashboard_files(only=None):
    files = sorted(
        DIST.glob("*.json")
    )

    if only:
        mapping = {
            p.stem: p
            for p in files
        }
        missing = [
            x for x in only
            if x not in mapping
        ]
        if missing:
            raise ValueError(
                "dist 中不存在："
                + ", ".join(missing)
            )
        files = [
            mapping[x]
            for x in only
        ]

    if not files:
        raise ValueError(
            "dist 中没有 Dashboard JSON"
        )
    return files


def list_folders():
    ns = urllib.parse.quote(
        GRAFANA_NAMESPACE,
        safe="",
    )
    path = (
        "/apis/folder.grafana.app/v1"
        f"/namespaces/{ns}/folders"
    )

    status, payload = http_json(
        "GET",
        path,
    )
    if status != 200:
        raise RuntimeError(
            f"读取 Folder 失败 HTTP {status}: "
            f"{json.dumps(payload, ensure_ascii=False)}"
        )

    if isinstance(payload, dict):
        items = payload.get("items", [])
    elif isinstance(payload, list):
        items = payload
    else:
        items = []

    if not items:
        print(
            "没有找到 Folder。"
            "\n若不设置 GRAFANA_FOLDER_UID，"
            "Dashboard 会进入 General。"
        )
        return

    print(
        f"{'Folder UID':<28}  标题"
    )
    print(
        "-" * 60
    )

    for item in items:
        metadata = item.get(
            "metadata",
            {},
        )
        spec = item.get(
            "spec",
            {},
        )
        uid = metadata.get(
            "name",
            "",
        )
        title = spec.get(
            "title",
            "",
        )
        print(
            f"{uid:<28}  {title}"
        )

    print(
        "\n把目标 Folder 第一列的值填入："
        "\nGRAFANA_FOLDER_UID=..."
    )


def sync_dashboard(path: Path, dry_run=False):
    raw = json.loads(
        path.read_text(
            encoding="utf-8",
        )
    )
    resource = clean_resource(raw)
    version, collection, item = (
        resource_paths(resource)
    )

    name = resource[
        "metadata"
    ]["name"]
    title = resource[
        "spec"
    ].get(
        "title",
        path.stem,
    )

    if dry_run:
        print(
            f"[DRY] {path.stem:8s}  {title}\n"
            f"      api={version}\n"
            f"      dashboardUid={name}\n"
            f"      folder={GRAFANA_FOLDER_UID or 'General'}"
        )
        return {
            "action": "dry-run",
            "dashboardUid": name,
            "title": title,
        }

    status, current = http_json(
        "GET",
        item,
    )

    if status == 404:
        cstatus, created = http_json(
            "POST",
            collection,
            resource,
        )

        if cstatus not in (200, 201):
            raise RuntimeError(
                f"创建失败 HTTP {cstatus}: "
                f"{json.dumps(created, ensure_ascii=False)}"
            )

        return {
            "action": "created",
            "dashboardUid": name,
            "title": title,
            "response": created,
        }

    if status != 200:
        raise RuntimeError(
            f"检查 Dashboard 失败 HTTP {status}: "
            f"{json.dumps(current, ensure_ascii=False)}"
        )

    ustatus, updated = http_json(
        "PUT",
        item,
        resource,
    )

    if ustatus not in (200, 201):
        raise RuntimeError(
            f"更新失败 HTTP {ustatus}: "
            f"{json.dumps(updated, ensure_ascii=False)}"
        )

    return {
        "action": "updated",
        "dashboardUid": name,
        "title": title,
        "response": updated,
    }


def external_share_base(dashboard_uid: str):
    quoted = urllib.parse.quote(
        dashboard_uid,
        safe="",
    )
    return (
        f"/api/dashboards/uid/{quoted}"
        "/public-dashboards"
    )


def ensure_external_share(
    dashboard_uid: str,
):
    """
    返回：
      {
        publicDashboardUid,
        accessToken,
        url,
        action
      }
    """
    base_path = external_share_base(
        dashboard_uid
    )

    status, existing = http_json(
        "GET",
        base_path,
    )

    if status == 404:
        body = {
            "isEnabled": True,
            "annotationsEnabled": SHARE_ANNOTATIONS,
            "timeSelectionEnabled": SHARE_TIME_RANGE,
            "share": "public",
        }

        cstatus, created = http_json(
            "POST",
            base_path,
            body,
        )

        if cstatus not in (200, 201):
            raise RuntimeError(
                f"创建 External Share 失败 HTTP {cstatus}: "
                f"{json.dumps(created, ensure_ascii=False)}"
            )

        public_uid = created.get("uid")
        access_token = created.get(
            "accessToken"
        )

        if not access_token:
            # 某些版本 POST 响应字段不完整，再 GET 一次。
            gstatus, fetched = http_json(
                "GET",
                base_path,
            )
            if gstatus == 200:
                created = fetched
                public_uid = fetched.get(
                    "uid",
                    public_uid,
                )
                access_token = fetched.get(
                    "accessToken",
                )

        if not access_token:
            raise RuntimeError(
                "External Share 已创建，但响应中没有 accessToken"
            )

        return {
            "action": "created",
            "publicDashboardUid": public_uid,
            "accessToken": access_token,
            "url": (
                f"{GRAFANA_PUBLIC_URL}"
                f"/public-dashboards/{access_token}"
            ),
        }

    if status != 200:
        raise RuntimeError(
            f"读取 External Share 失败 HTTP {status}: "
            f"{json.dumps(existing, ensure_ascii=False)}"
        )

    public_uid = existing.get("uid")
    access_token = existing.get(
        "accessToken"
    )

    needs_patch = (
        not existing.get(
            "isEnabled",
            True,
        )
        or existing.get(
            "timeSelectionEnabled"
        ) != SHARE_TIME_RANGE
        or existing.get(
            "annotationsEnabled"
        ) != SHARE_ANNOTATIONS
    )

    if needs_patch:
        if not public_uid:
            raise RuntimeError(
                "已有 External Share，但缺少 uid，无法更新"
            )

        quoted_public_uid = urllib.parse.quote(
            str(public_uid),
            safe="",
        )

        patch_path = (
            f"{base_path}/{quoted_public_uid}"
        )

        pstatus, patched = http_json(
            "PATCH",
            patch_path,
            {
                "isEnabled": True,
                "annotationsEnabled": SHARE_ANNOTATIONS,
                "timeSelectionEnabled": SHARE_TIME_RANGE,
            },
        )

        if pstatus not in (200, 204):
            raise RuntimeError(
                f"更新 External Share 失败 HTTP {pstatus}: "
                f"{json.dumps(patched, ensure_ascii=False)}"
            )

        # PATCH 经常无 body，再 GET 取得最新 token/config。
        gstatus, fetched = http_json(
            "GET",
            base_path,
        )
        if gstatus == 200:
            existing = fetched
            public_uid = fetched.get(
                "uid",
                public_uid,
            )
            access_token = fetched.get(
                "accessToken",
                access_token,
            )

        action = "updated"
    else:
        action = "existing"

    if not access_token:
        raise RuntimeError(
            "External Share 存在，但未取得 accessToken"
        )

    return {
        "action": action,
        "publicDashboardUid": public_uid,
        "accessToken": access_token,
        "url": (
            f"{GRAFANA_PUBLIC_URL}"
            f"/public-dashboards/{access_token}"
        ),
    }


def load_existing_links():
    if not PUBLIC_LINKS_JSON.exists():
        return {}

    try:
        data = json.loads(
            PUBLIC_LINKS_JSON.read_text(
                encoding="utf-8",
            )
        )
        if isinstance(data, dict):
            return data
    except Exception:
        pass
    return {}


def write_public_links(links: dict):
    ordered = dict(
        sorted(
            links.items(),
            key=lambda x: x[0],
        )
    )

    PUBLIC_LINKS_JSON.write_text(
        json.dumps(
            ordered,
            ensure_ascii=False,
            indent=2,
        )
        + "\n",
        encoding="utf-8",
    )

    with PUBLIC_LINKS_CSV.open(
        "w",
        encoding="utf-8-sig",
        newline="",
    ) as f:
        writer = csv.writer(f)
        writer.writerow(
            [
                "building",
                "title",
                "dashboard_uid",
                "public_dashboard_uid",
                "url",
            ]
        )

        for bid, info in ordered.items():
            writer.writerow(
                [
                    bid,
                    info.get("title", ""),
                    info.get(
                        "dashboardUid",
                        "",
                    ),
                    info.get(
                        "publicDashboardUid",
                        "",
                    ),
                    info.get("url", ""),
                ]
            )


def main():
    global SSL_CONTEXT

    args = parse_args()
    require_config(args)
    SSL_CONTEXT = ssl_context()

    if args.list_folders:
        try:
            list_folders()
        except Exception as e:
            print(
                f"列出 Folder 失败：{e}",
                file=sys.stderr,
            )
            raise SystemExit(1)
        return

    do_share = SHARE_EXTERNAL
    if args.share:
        do_share = True
    elif args.no_share:
        do_share = False

    if args.dry_run:
        # dry-run 不会创建分享链接。
        do_share = False

    if not args.no_generate:
        try:
            generate()
        except subprocess.CalledProcessError as e:
            print(
                f"生成 Dashboard 失败：{e}",
                file=sys.stderr,
            )
            raise SystemExit(1)

    try:
        files = load_dashboard_files(
            args.only
        )
    except Exception as e:
        print(
            f"读取 dist 失败：{e}",
            file=sys.stderr,
        )
        raise SystemExit(1)

    print(
        f"\nGrafana: {GRAFANA_URL or '(dry-run 未指定)'}"
        f"\nPublic URL: {GRAFANA_PUBLIC_URL or '(同 Grafana URL)'}"
        f"\nNamespace: {GRAFANA_NAMESPACE}"
        f"\nFolder UID: {GRAFANA_FOLDER_UID or '(General)'}"
        f"\nDashboard 数量: {len(files)}"
        f"\nExternal Share: {'开启' if do_share else '关闭'}"
        f"\n分享时间范围选择: {SHARE_TIME_RANGE}"
        f"\n分享 annotations: {SHARE_ANNOTATIONS}"
        "\n"
    )

    stats = {
        "created": 0,
        "updated": 0,
        "dry-run": 0,
        "failed": 0,
        "share_created": 0,
        "share_updated": 0,
        "share_existing": 0,
        "share_failed": 0,
    }

    failures = []
    links = load_existing_links()

    for i, path in enumerate(
        files,
        start=1,
    ):
        bid = path.stem

        try:
            result = sync_dashboard(
                path,
                args.dry_run,
            )
            action = result["action"]
            stats[action] += 1

            if action == "created":
                print(
                    f"[{i:02d}/{len(files):02d}] "
                    f"✓ 创建  {bid}"
                )
            elif action == "updated":
                print(
                    f"[{i:02d}/{len(files):02d}] "
                    f"✓ 更新  {bid}"
                )
            else:
                print(
                    f"[{i:02d}/{len(files):02d}] "
                    f"✓ 检查  {bid}"
                )

            if do_share:
                try:
                    share = ensure_external_share(
                        result["dashboardUid"]
                    )

                    share_action = share[
                        "action"
                    ]
                    stats[
                        f"share_{share_action}"
                    ] += 1

                    links[bid] = {
                        "title": result["title"],
                        "dashboardUid": result[
                            "dashboardUid"
                        ],
                        "publicDashboardUid": share.get(
                            "publicDashboardUid"
                        ),
                        "accessToken": share[
                            "accessToken"
                        ],
                        "url": share["url"],
                    }

                    print(
                        f"           ↳ Share "
                        f"{share_action}: "
                        f"{share['url']}"
                    )

                except Exception as e:
                    stats["share_failed"] += 1
                    failures.append(
                        (
                            bid,
                            f"External Share: {e}",
                        )
                    )
                    print(
                        f"           ✗ Share 失败: {e}",
                        file=sys.stderr,
                    )

        except Exception as e:
            stats["failed"] += 1
            failures.append(
                (
                    bid,
                    f"Dashboard: {e}",
                )
            )
            print(
                f"[{i:02d}/{len(files):02d}] "
                f"✗ Dashboard 失败 {bid}: {e}",
                file=sys.stderr,
            )

    if do_share:
        write_public_links(links)

    print(
        "\n========== 同步结果 =========="
    )

    if args.dry_run:
        print(
            f"检查：{stats['dry-run']}"
        )
    else:
        print(
            f"Dashboard 创建：{stats['created']}"
        )
        print(
            f"Dashboard 更新：{stats['updated']}"
        )

    print(
        f"Dashboard 失败：{stats['failed']}"
    )

    if do_share:
        print(
            f"Share 新建：{stats['share_created']}"
        )
        print(
            f"Share 更新：{stats['share_updated']}"
        )
        print(
            f"Share 已存在：{stats['share_existing']}"
        )
        print(
            f"Share 失败：{stats['share_failed']}"
        )
        print(
            f"\n公开链接：{PUBLIC_LINKS_JSON}"
        )
        print(
            f"公开链接 CSV：{PUBLIC_LINKS_CSV}"
        )

    if failures:
        print(
            "\n失败项目："
        )
        for bid, reason in failures:
            print(
                f"  - {bid}: {reason}"
            )
        raise SystemExit(1)


if __name__ == "__main__":
    main()
