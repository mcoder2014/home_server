# 文章收藏的作者绑定与发文权限

博客使用数据库账号。启用前执行 `domain/dal/migrations/20261129_user_permissions.sql` 和 `domain/dal/migrations/20261129_blog_posts.sql`，配置 `identity_source: database`、`blogs.enabled` 和博客私有存储目录。用户权限迁移单独创建一张表。旧安装在关闭博客、尚未迁移时仍按原方式登录。数据库账号模式在启动时检查权限表；表已安装时，关闭博客也会继续执行登录禁令。

## 首次收录外部作者

1. 采集者登录「应用凭证」，创建或修改自己的应用，选中 `blogs:import`，记下应用 ID。令牌通过现有 `POST /api/auth/token` 的 `client_credentials` 协议取得。
2. 管理员登录本站，使用下列接口创建绑定。管理员写请求沿用本站 HTTPS、Origin、会话 Cookie 与 `X-CSRF-Token`，正文要求管理员当前密码和操作原因。应用必须有效且已获导入范围。
3. 服务端用来源平台和原始作者 ID 找到固定绑定。首次创建时在同一事务创建专用的外部作者账号、禁止登录的权限、绑定和审计。导入的文章使用这个账号署名，归采集应用的所有者管理。来源 ID 按字符串保存，前导零和大小写均保留。

| 操作 | 接口与参数 |
|---|---|
| 查询绑定 | `GET /api/admin/blog-authors/{source}/{external_id}`。返回平台、来源 ID、站内作者 ID、所有者 ID、应用 ID 和修订号。 |
| 建立绑定 | `PUT /api/admin/blog-authors/{source}/{external_id}`，携带 `If-None-Match: *`。包含首次显示名称和应用 ID。 |
| 更换采集应用 | 同一 PUT 路径，携带 `If-Match: 当前绑定修订号` 和新应用 ID。新旧应用须属于同一个本站用户，原文章、作者与所有者均沿用。 |

下例在路径 `/api/admin/blog-authors/example/writer-42` 创建演示绑定。应用 ID 为 JSON 字符串。

```json
{
  "display_name": "示例作者",
  "application_id": "123",
  "current_password": "<管理员当前密码>",
  "reason": "归档该作者的历史原帖"
}
```

外部作者使用独立的内部账号名，与真人重名也能正确归属。系统不生成可用密码和登录别名。应用只可以向受管绑定写稿。更换应用后旧应用失去该作者的写入权限。缺少绑定、应用已撤销、来源 ID 不匹配时无法导入。绑定读写通过单独的管理员接口，修改会写入现有管理审计。

外部作者身份保留其历史署名和来源绑定。管理员可以封禁、恢复该身份以暂停或重新接受导入；删除账号操作仅适用于普通账号。

## 禁止和恢复发文

管理员通过 `GET /api/admin/users/{id}` 取得用户的 `revision`，通过 `GET /api/admin/users/{id}/permissions` 查看 `account.login` 与 `blogs.publish` 的生效设置。更新时携带 `If-Match: 用户修订号`，正文为 `{"effect":"deny","current_password":"<管理员当前密码>","reason":"原因"}`。将 `effect` 改为 `default` 可恢复普通账号的默认权限。

| 管理接口 | 生效范围 |
|---|---|
| `PUT /api/admin/users/{id}/blog-publish-permission` | 禁止该用户自己发文章、名下应用导入文章。已登录用户仍可阅读，所有者可收紧已有文章的可见范围。管理对象为采集者账号。 |
| `PUT /api/admin/users/{id}/login-permission` | 禁止网站登录及 WebDAV 密码认证，既有会话失效，其名下应用被停用。恢复登录后需重新登录，应用需另行启用。外部作者永久禁止真实登录。 |

两个权限点各自维护。更新需要管理员重新验密并通过版本校验，权限、关联凭据和审计在同一事务内提交。重复更新遇到修订冲突时，重新查询当前值和修订号。
