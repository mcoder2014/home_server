# 文章收藏

登录 Home Server 后，从首页进入「文章收藏」（`/blogs`）。页面顶部是 Codex「写作校样」，下方按原发布时间从新到旧展示自写文章和采集的原帖。时间相同的文章按站内 ID 排序。点击「阅读更早的文章」接着上次的位置向前翻。

## 自己写一篇

1. 输入正文，标题可省略。选中文字点「加粗」，跨段选中时逐段加粗，引用仍保留原排版。把光标放在要引用的行点「引用」。点「配图」可以一次选择多张图片，也可以只发图片。
2. 点「看校样」检查正文、引用和图片的阅读效果。准备私人笔记时，把发布范围选为「仅自己可见」。默认范围是「登录用户可见」。
3. 发布后在时间线查看。文章所有者可以在署名旁调整可见范围，原图和正文使用同一套权限。发文权限被暂停后仍可阅读，也可将自己的已有文章收为私有。

## 收藏一位作者的历史发言

| 顺序 | 谁来做 | 使用的功能与完成标志 |
| --- | --- | --- |
| 1. 确定范围 | 采集者 | 在来源站核对作者主页、原始账号 ID 和历史范围。收录本人主帖，保留原文地址、发布时间和配图顺序。 |
| 2. 授权采集 | 采集者、管理员 | 采集者在「应用凭证」创建带 `blogs:import` 的应用。管理员把来源及原作者 ID 绑定到该应用。绑定后即使作者改名，文章仍归同一身份。 |
| 3. 试传一篇 | 采集者 | 选一篇带图原帖，按学习用途选择可见性。打开时间线，核对昵称、头像、原日期和图片，点「查看原文」比对。重传同一篇会返回原来的站内 ID。 |
| 4. 回填历史 | 采集者 | 脚本从新到旧传入档案。每篇得到成功回执才记进度。中途退出可重跑同一命令。 |
| 5. 复习和补收 | 采集者 | 在时间线顺着日期对读同一话题，把自己的判断写成一篇新笔记。以后手动运行更新命令，补入新帖及来源修订。 |

在 `life_tools` 工作目录下，下面三条命令分别用于试传、回填本机档案和日常补收。先设置 `CQ_HOME_SERVER_BASE_URL`、`PYTHONPATH` 与凭证文件路径，在第一条命令中把 `POST_ID` 替换为真实原帖编号。首次在线采集使用本机已登录的 Chrome 取得作者头像。发现需要读取的正文时，按本机导入页提示从且慢复制该页，返回导入页粘贴。完整设置和离线头像说明见 [且慢采集器](https://github.com/mcoder2014/life_tools/blob/master/docs/gui/qieman_reader.md)。

```sh
python3 gui/qieman_reader/reader.py update --target home-server --post-id "$POST_ID" --visibility owner --credentials-file "$BLOG_CREDENTIALS"
python3 gui/qieman_reader/reader.py update --target home-server --archive-only --visibility owner --credentials-file "$BLOG_CREDENTIALS"
python3 gui/qieman_reader/reader.py update --target home-server --visibility owner --credentials-file "$BLOG_CREDENTIALS"
```

## 接入其他来源的脚本

沿用应用的 AK/SK 向 `POST /api/auth/token` 换取短期 Bearer。来源已绑定时，按真实 ID 调用 `PUT /api/blogs/imports/{source}/{external_user_id}/posts/{source_post_id}`。首次导入的范围默认是 `authenticated`，仅本人学习时传 `owner`。ID 按字符串取值，时间带时区。

以下是纯文本导入的 JSON。图片导入改用 `multipart/form-data`，将同一份 JSON 放入名为 `payload` 的表单字段，在 `body` 的对应位置加入 `{"type":"image","file_ref":"photo1","label":"说明"}`，以文件字段 `photo1` 上传原图。要同步作者头像，在 `author.avatar_file` 写入另一个文件字段名并上传 JPEG 或 PNG。

```json
{
  "author": {"display_name": "示例作者"},
  "published_at": "2026-09-18T09:00:00+08:00",
  "source_updated_at": "2026-09-18T10:30:00+08:00",
  "source_url": "https://example.org/posts/42",
  "visibility": "owner",
  "body": [
    {"type": "paragraph", "text": "今天记下的一个**问题**。"},
    {"type": "quote", "text": "当时的判断依赖哪些条件？"}
  ]
}
```

| 导入结果 | 脚本应如何处理 |
| --- | --- |
| HTTP 201，`created` | 记下回执 `data.id` 与来源版本。 |
| HTTP 200，`updated` 或 `unchanged` | 较新修订更新同篇文章。重复或较旧版本沿用原 ID，保留所有者在站内设定的可见性。 |
| HTTP 409 | 来源修订时间相同但正文、图片或来源元数据有差异，核对上游版本后再同步。 |
| HTTP 403 / 413 / 422 / 429 | 分别检查授权与绑定、上传体积、正文与图片引用、所有者篇数。失败的请求不推进采集进度。 |

正常发布通过 `POST /api/blogs/posts` 使用本站会话、CSRF 和每份草稿独立的 `client_request_id`。列表 `GET /api/blogs/posts` 返回 `items`、`can_publish` 和 `next_cursor`。详情、原图和更改可见性的路径分别为 `GET /api/blogs/posts/{id}`、`GET /api/blogs/posts/{id}/images/{image_id}` 和 `PATCH /api/blogs/posts/{id}`。每篇可用段落、引用、加粗和有序配图。配图允许 JPEG、PNG、GIF、WebP，单图最多 8 MiB、4,000 万像素，JSON 最多 1 MiB，整个 multipart 请求最多 64 MiB。

当导入版本落后于站内记录时，回执为 `unchanged` 并带有 `"source_newer": true`。这篇请求里的作者资料也被跳过，脚本可随下一篇当前版本的原帖提交资料。

## 启用、备份与回退

- 使用已有数据库账号模式和应用凭证。先对照现有表执行 `domain/dal/migrations/20261129_user_permissions.sql`、`domain/dal/migrations/20261129_blog_posts.sql`。两张表分别存单项权限、文章。外部作者、头像、绑定和审计复用既有存储，图片在文章正文中按 ID 和顺序关联。
- 在 `config.yaml` 设置 `blogs.enabled: true` 和独立的 `blogs.storage_root` 绝对路径。服务账号需要写入权限，应与 WebDAV、网页托管、说明书、文件分享的目录分开。安装前端、后端和同源代理后重新启动。详见 [Pi 部署说明](../deploy/pi/README.md#文章收藏)。
- 每位所有者的自写和导入文章合计最多 1,000,000 篇。达到上限仍可读取、重复导入和修订已有文章。新建时才在主库按所有者计数。数据库和相应私有配图目录需在同一恢复点备份。
- 关闭 `blogs.enabled` 并重启可收起页面、接口。保留迁移表、作者身份和图片，可再次启用。已有登录禁令继续生效。绑定、禁发与恢复步骤见 [作者权限](blog-auth.md)，异常停机后的文件核对见 [配图维护](blog-media-maintenance.md)。

## 百万篇的实测边界

在隔离的 MariaDB 10.11.20 上，向同一所有者写入合成文章，在时间线中部读取 20 篇。下表为暖缓存 5 次测量的中位数。计数是新增文章时事务中的一个步骤，阅读列是从 HTTP 请求到返回整页的耗时。

| 所有者文章数 | 新增前的精确计数 | 时间线中部读取 20 篇 |
| ---: | ---: | ---: |
| 662 | 0.19 ms | 1.02 ms |
| 100,000 | 14.44 ms | 1.05 ms |
| 1,000,000 | 144.95 ms | 1.41 ms |

两路时间线查询各读取 21 个索引项。在已有 999,999 篇时，同时创建一篇原创和一篇导入，数据库中观察到两笔事务都在等待同一所有者。最终一次创建成功，另一次收到 429。满额后原帖重传及较新修订仍沿用原 ID。大账号新增文章逐次计数的成本随篇数增加；Pi 的磁盘、负载与本次开发机不同。复验用例为 `TestHTTPBlogMillionPostQuotaAndPlans`，通过 `BLOGS_SCALE_TEST=1` 在专用的合成测试库中显式启用。
