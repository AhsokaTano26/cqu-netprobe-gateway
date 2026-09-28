# CQU NetProbe 楼栋详情 Dashboard 批量工具

用于批量生成、同步并公开分享 Grafana 楼栋详情 Dashboard。

当前楼栋：

- A区（`spba`）：14 栋
- B区（`spbb`）：13 栋
- C区（`spbc`）：5 栋
- 虎溪（`hx`）：36 栋
- 两江（`lj`）：2 栋
- 合计：**70 栋**

## 1. 准备 `.env`

```bash
cp .env.example .env
nano .env
```

推荐：

```dotenv
GRAFANA_URL=https://grafana.example.com
GRAFANA_PUBLIC_URL=https://grafana.example.com
GRAFANA_TOKEN=glsa_xxxxxxxxx

GRAFANA_NAMESPACE=default
GRAFANA_FOLDER_UID=

GRAFANA_SHARE_EXTERNAL=true
GRAFANA_SHARE_TIME_RANGE=true
GRAFANA_SHARE_ANNOTATIONS=false

GRAFANA_VERIFY_TLS=true
```

`.env` 已被 `.gitignore` 忽略。

---

## 2. Folder UID 怎么找

最简单：

```bash
uv run --with pyyaml publish.py --list-folders
```

例如输出：

```text
Folder UID                    标题
------------------------------------------------------------
fef30w4jaxla8b                CQU NetProbe · 楼栋详情
abc123xyz                     Network
```

那么 `.env` 填：

```dotenv
GRAFANA_FOLDER_UID=fef30w4jaxla8b
```

这里所谓 Folder UID 对应 Grafana 新 Folder API 资源的：

```json
{
  "metadata": {
    "name": "fef30w4jaxla8b"
  }
}
```

Dashboard 会写入：

```json
"annotations": {
  "grafana.app/folder": "fef30w4jaxla8b"
}
```

如果留空：

```dotenv
GRAFANA_FOLDER_UID=
```

则 Dashboard 放进 **General**。

---

## 3. 第一次先 Dry Run

```bash
uv run --with pyyaml publish.py --dry-run
```

不会修改 Grafana，也不会创建公开链接。

---

## 4. 先测试一栋

```bash
uv run --with pyyaml publish.py --only zy05
```

如果：

```dotenv
GRAFANA_SHARE_EXTERNAL=true
```

那么脚本会：

```text
生成 zy05.json
  ↓
创建/更新 Dashboard
  ↓
创建或恢复 Share externally
  ↓
取得 accessToken
  ↓
生成公开 URL
```

类似：

```text
https://grafana.example.com/public-dashboards/xxxxxxxx
```

---

## 5. 一次同步全部 70 栋

```bash
uv run --with pyyaml publish.py
```

最终生成：

```text
public-links.json
public-links.csv
```

### public-links.json

例如：

```json
{
  "zy05": {
    "title": "竹园5栋 · 网络详情",
    "dashboardUid": "cqu-netprobe-building-zy05-icmp-http",
    "publicDashboardUid": "...",
    "accessToken": "...",
    "url": "https://grafana.example.com/public-dashboards/..."
  }
}
```

### public-links.csv

方便直接给前端、Excel 或其他脚本使用：

```csv
building,title,dashboard_uid,public_dashboard_uid,url
zy05,竹园5栋 · 网络详情,cqu-netprobe-building-zy05-icmp-http,...,https://...
```

---

## 6. 常用命令

只同步指定楼栋：

```bash
uv run --with pyyaml publish.py --only zy05 sy03 hy01
```

本次强制创建 External Share：

```bash
uv run --with pyyaml publish.py --share
```

本次只同步 Dashboard、不碰分享链接：

```bash
uv run --with pyyaml publish.py --no-share
```

不重新生成 JSON：

```bash
uv run --with pyyaml publish.py --no-generate
```

列出 Folder：

```bash
uv run --with pyyaml publish.py --list-folders
```

---

## 7. 权限

Dashboard 批量创建/更新需要 Service Account Token 具备 Dashboard / Folder 相应权限。

**External Share 的权限要求更高。**
Grafana 默认只允许组织 Admin 创建公开 Dashboard；Grafana Enterprise / Cloud RBAC 可以单独授予 Public Dashboard writer 一类权限。

如果出现：

```text
403 Access denied
```

而 Dashboard 本身可以创建成功、只有 Share 失败，通常就是 Service Account 缺少公开分享权限。

---

## 8. 安全

`Share externally -> Anyone with the link` 产生的链接无需登录即可访问。

脚本把：

```text
accessToken
```

写进 `public-links.json`。

因此：

- 不要把 `public-links.json` 提交到公开仓库；
- `.gitignore` 应忽略它；
- `.env` 和 `GRAFANA_TOKEN` 更不能提交；
- `public-links.csv` 同样建议忽略。
