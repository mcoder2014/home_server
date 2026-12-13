# 网页托管列表和文件夹

项目仍以全局唯一的 slug 发布到 `/p/{slug}/`。文件夹只组织本人的项目，分享成员、密码、统计、评论和 ZIP 内路径都与目录无关。管理界面通过登录账号的 `capabilities.web_library` 选择新版，旧版可从 `/web-share?legacy=1` 进入。

## 升级与首次安装

先按部署说明准备现有网页托管表和评论表。首次安装从 `20260909_web_projects.sql` 开始，旧项目依原有文档完成枚举迁移。当前版本要求已执行 `20260916_web_comments.sql`，数据库账号模式还要包含账号与审核字段。以下步骤使用 MariaDB 10.11。

1. 限制写入并备份现有数据库、网页存储、配置及前后端版本。检查 `SHOW INDEX FROM web_project` 并记录项目修订号、当前版本和时间戳。
2. 在目标库执行一次 `domain/dal/migrations/20261213_web_library.sql`。新增 `folder_id` 默认 0，三个索引分别覆盖账号内的时间排序、文件夹过滤和状态过滤。`web_project_folder` 保存父子关系和同级唯一名称，`web_project_gram` 保存可重建的搜索词。旧版仍可使用原有列。
3. 将启动配置 `web_projects.library_mode` 设为 `index`，更新所有写入节点。此时保留旧界面，新增写入维护标题和搜索词。没有此字段的实例保持原表兼容行为。
4. 编译 `./cmd/web-library-backfill`，以服务账号在本机执行 `web-library-backfill -conf /etc/home_server/server.yaml` 预检。确认文件和数据库均可读，再追加 `-apply`。每批按所有者和项目 ID 扫描 100 条，每个项目单独提交。遇到异常或并发修改时检查错误并用输出的 `-owner` 和 `-after` 继续。完整重跑可以修复停写期间的索引。保留未到期的回收站记录，排除已过期记录。
5. 对比前后修订号、时间戳和当前版本。确认有效项目和有检索词的项目集合一致、所有当前版本均有 `extra.title_version=1`，再将 `library_mode` 设为 `enabled`，启动配套前后端。验证两套 URL 前缀、访问控制、排序、搜索和目录写入。

需要关闭新界面和目录操作时退回 `index` 并重启。需要回滚程序时恢复旧配置和旧 release，保留新增列与表，重新启用前再次回填。不得通过还原旧库来覆盖上线后的正常写入。

## 数据流

| 操作 | 写入和约束 |
| --- | --- |
| 上传 HTML 或 ZIP | 在暂存区读取指定入口的前 256 KiB。取第一个静态标题，合并空白，最多 256 个字符。空标题记录原因，脚本和外部资源不会运行。 |
| 发布、回滚 | 先在事务外读取旧版缺失的标题，锁内复核版本、摘要和修订号，原子更新当前指针与检索词。单纯上传不改变列表。 |
| 新建或重命名网页 | 分字段生成去重的单字符及相邻双字符，只写入发生变化的词。搜索按规范化小写子串复核，百分号没有通配含义。 |
| 移动目录 | 同一账号的结构操作锁定隐藏的 0 号根节点。批量取祖先检查环，移动时用有界递归查询计算子树高度。目标深度加子树高度不得超过 10。 |
| 移动网页 | 网页本身不计层数。移动修改修订号和更新时间，原地移动保持不变。过期清理解除目录归属、删除词表记录，包括从未发布的空草稿。 |

## HTTP 接口

下表路径均相对 `/api/web-share` 或 `/api/web-projects`。身份校验、应用读写作用域和浏览器 CSRF 规则沿用现有接口。ID 使用十进制字符串。修订更新在 `If-Match` 中提供正整数。旧的 `GET /` 列表保留项目 ID 降序和数字游标。

| 方法和路径 | 请求及响应 |
| --- | --- |
| GET /library | `scope=all、unfiled、folder、trash`，folder 需 `folder_id`。`q` 最多 300 字，仅允许 all 或 trash。`status` 支持 draft、enabled、disabled，回收站固定 deleted。`sort` 为 updated_desc 或 updated_asc。首屏可传 `include_counts=1`。返回项目、entry_title、match_fields、folder_path 和分页信息。 |
| GET /folders | `parent_id=0` 表示顶层。按名称键分页返回直属子目录、has_children 和 breadcrumbs。 |
| POST /folders | 必填 parent_id、name。名称去首尾空格，1 到 64 字。同级按 NFC 规范化及小写去重。 |
| PATCH /folders/:id | 提交 name 或 parent_id，可同时修改。 |
| DELETE /folders/:id | 仅删除空目录。回收站内及待清理项目仍占用目录。 |
| PUT /:id/folder | 提交 folder_id，0 表示未归档。返回位置、revision 和 update_time。 |
| POST 项目 | 可选 folder_id，省略表示未归档。创建重放仅在请求明确带目录时比较位置。 |

两种分页的 limit 默认 20，上限 100。时间游标使用微秒时间及 ID，并绑定账号和过滤条件。搜索单次最多复核 200 个候选。`continuation=scan` 表示继续查找，结果可为空。`matches` 表示已发现下一项命中，`end` 表示结束。检索词不能直接代表完整命中。普通列表不查询词表，目录路径用一次批量查询取得。高频词的数据库成本仍需监测。

越权资源按 404 处理，权限或审核限制返回 403。修订冲突、同级重名或非空目录返回 409。成环或超过 10 层返回 422。

## 页头和本地偏好

管理页的文件树宽度在 200 到 520 像素之间，按当前浏览器和账号保存。桌面支持拖动、方向键和双击复位。窄屏暂时收窄，手机使用抽屉。封面根据项目 ID 稳定生成，不加载托管内容。

已适配的增强网页可在 head 中加入 `<meta name="hs-toolbar" content="bar-v1">`，并使用 `padding-top: var(--hs-toolbar-height, 56px)` 为通栏保留空间。未声明的增强网页继续显示旧菜单。原始模式以及嵌入页面沿用原注入规则。
