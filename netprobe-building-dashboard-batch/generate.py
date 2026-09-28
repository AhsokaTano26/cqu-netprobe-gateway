#!/usr/bin/env python3
from pathlib import Path
import json
import re
import sys

try:
    import yaml
except ImportError:
    print("缺少 PyYAML。推荐：uv run --with pyyaml generate.py", file=sys.stderr)
    raise SystemExit(2)

ROOT = Path(__file__).resolve().parent
TEMPLATE = ROOT / "dashboard-template.json"
CONFIG = ROOT / "buildings.yaml"
DIST = ROOT / "dist"

ID_RE = re.compile(r"^[a-z0-9_]{1,16}$")


def load_buildings():
    data = yaml.safe_load(CONFIG.read_text(encoding="utf-8")) or {}
    buildings = data.get("buildings", [])
    if not isinstance(buildings, list) or not buildings:
        raise ValueError("buildings.yaml 中必须有非空 buildings 列表")

    required = ("campus", "id", "name", "building_group", "building_group_name")
    seen = set()
    normalized = []

    for item in buildings:
        if not isinstance(item, dict):
            raise ValueError(f"楼栋配置必须是对象：{item!r}")

        missing = [k for k in required if not str(item.get(k, "")).strip()]
        if missing:
            raise ValueError(f"楼栋配置缺少字段 {missing}: {item!r}")

        row = {k: str(item[k]).strip() for k in required}
        bid = row["id"]

        if not ID_RE.fullmatch(bid):
            raise ValueError(
                f"非法楼栋 id：{bid!r}；必须为小写字母/数字/下划线，且不超过 16 位"
            )
        if bid in seen:
            raise ValueError(f"重复楼栋 id：{bid}")

        seen.add(bid)
        normalized.append(row)

    return normalized


def render(building):
    raw = TEMPLATE.read_text(encoding="utf-8")
    replacements = {
        "{{CAMPUS_ID}}": building["campus"],
        "{{BUILDING_ID}}": building["id"],
        "{{BUILDING_NAME}}": building["name"],
        "{{BUILDING_GROUP}}": building["building_group"],
        "{{BUILDING_GROUP_NAME}}": building["building_group_name"],
    }
    for old, new in replacements.items():
        raw = raw.replace(old, new)

    if re.search(r"\{\{[A-Z0-9_]+\}\}", raw):
        raise ValueError(f"{building['id']} 仍存在未替换占位符")

    obj = json.loads(raw)

    # External sharing does not support template variables.
    obj["spec"]["variables"] = []

    # Every building selector must point to this dashboard's building.
    serialized = json.dumps(obj, ensure_ascii=False)
    selectors = re.findall(r'building=\\"([^\\"]+)\\"', serialized)
    wrong = sorted(set(v for v in selectors if v != building["id"]))
    if wrong:
        raise ValueError(f"{building['id']} 中发现错误 building selector：{wrong}")
    if not selectors:
        raise ValueError(f"{building['id']} 未发现任何 building selector")

    return obj


def main():
    DIST.mkdir(exist_ok=True)
    buildings = load_buildings()

    for path in DIST.glob("*.json"):
        path.unlink()

    campus_counts = {}
    for building in buildings:
        obj = render(building)
        out = DIST / f"{building['id']}.json"
        out.write_text(
            json.dumps(obj, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8",
        )
        campus_counts[building["campus"]] = campus_counts.get(building["campus"], 0) + 1
        print(
            f"✓ {building['campus']:5s}  {building['id']:8s} "
            f"-> {out.name:12s}  {building['name']}"
        )

    print(f"\n共生成 {len(buildings)} 个 Dashboard")
    print("校区统计：" + " / ".join(f"{k}={v}" for k, v in campus_counts.items()))


if __name__ == "__main__":
    main()
