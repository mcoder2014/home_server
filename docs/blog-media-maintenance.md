# 博客私有配图维护

博客图片在提交文章事务前落盘。服务进程意外退出、提交结果不明或旧图片删除失败，都可能留下没有文章引用的文件。维护工具核对主库 `blog_posts.body_json` 中的每一个图片键，再扫描这套部署的 `blogs.storage_root`。用户头像保存在账号头像表中。

## 预览

修订返回 `updated` 或重传返回 `unchanged` 后，回执即代表该文章已确认。若清理旧图或多余的上传文件失败，服务会记录 `blog image cleanup incomplete`，可凭该请求的日志 ID 排查，再用下方命令核对磁盘。数据库提交结果不明时，本次文件留待对账。

在存放该博客媒体目录的 Linux 主机运行，需要 Python 3 和 `mysql` 客户端。给只读账号授予该主库 `blog_posts` 的 SELECT 权限。用一个仅属主可读写的客户端配置文件保存连接方式和凭证，文件内的 `[client]` 应指向运行配置所使用的 MySQL 主库。检查服务配置中的数据库名和媒体根目录后运行以下命令。

```bash
python3 script/blog_media_gc.py \
  --defaults-file /etc/home_server/blog-gc-client.cnf \
  --database home_server \
  --storage-root /var/lib/home_server/blogs
```

输出 JSON 包含文章数、当前被引用的文件数、候选文件数和总字节数。加 `--list` 可打印全部候选文件的相对路径。正式目录中的文件形如 `账号ID/图片ID/32位十六进制名`，未完成的上传位于 `.staging/upload-数字`。

## 在停写窗口执行

1. 停止所有能写这套库或媒体目录的 Home Server 实例、导入程序和维护任务，确认在途事务已经完成。在清理结束前保持停写。
2. 在停写窗口重新运行预览，核对候选路径及总量，复制 `preview_sha256`。
3. 在同一台主机、同一主库、同一目录执行下列命令，将示例中的摘要替换为本轮结果。工具会重新读取完整快照、扫描全部文件，并在实际删除每个候选时核对文件身份。

```bash
python3 script/blog_media_gc.py \
  --defaults-file /etc/home_server/blog-gc-client.cnf \
  --database home_server \
  --storage-root /var/lib/home_server/blogs \
  --writers-stopped --apply 这里填预览输出的64位摘要
```

4. 核对 `removed`，再运行一次预览，确认候选数量后恢复服务。若中途磁盘报错，先查看现状，再以新的预览继续。

## 扫描边界

工具在主库的只读一致性事务里按主键扫描所有文章，检查起始总数、最大 ID、行顺序、结束标记和客户端退出状态。流式解析的正文只在内存中停留一篇，私有临时 SQLite 文件只保存图片键和文件身份信息。百万篇扫描需要为临时索引预留与图片数量相称的磁盘空间。可用 `TMPDIR` 选择私有临时卷。

引用缺失、未知内容块、库名不符、只读副本、符号链接、硬链接、跨设备子目录或无法识别的文件均会中止清理。若库内没有任何图片引用、目录里却有已落盘文件，预览会标出 `unverified_root` 并拒绝正式删除。此时应核对数据库和目录配对，逐一确认孤立文件的归属。清理仅移除候选文件，数值 ID 目录会保留。
