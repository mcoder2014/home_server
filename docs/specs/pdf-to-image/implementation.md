# PDF 转图片

登录后，从首页服务卡片或顶部导航进入 `/pdf-to-image`。电脑可以拖入 PDF，手机可从系统文件选择器选取。选择多份时逐份处理，每份可以使用不同的选页和导出参数。

| 要完成的事 | 操作 | 结果 |
| --- | --- | --- |
| 按页保存高清图片 | 全选或输入 `7,2-4,1`，选择逐页导出 | 按 7、2、3、4、1 的顺序输出，文件名含原页码。可同时生成 ZIP |
| 把几张扫描件拼在一起 | 旋转页面，调整顺序，选择纵向或横向拼接 | 默认纵向等宽、横向等高，可保留原比例并设置间距和底色 |
| 控制文件尺寸 | 选择 DPI 或指定宽度，横向拼接可指定高度 | 提交前显示预计像素和张数。超出格式边长或总像素时按页分段，用户确认后再导出 |
| 离开页面后取回文件 | 上传完成并提交，再从「最近导出」打开 | 同一账号可查看进度、取消、下载或删除。手机优先加载缩略图 |

**文件名按实际导出的图片张数确定。** 例如上传 `旅行手记.v2.PDF`，只导出第 7 页或把多页拼成一张时，文件名为 `旅行手记.v2.png`。按第 7、2 页逐页导出时，得到 `旅行手记.v2-7.png` 和 `旅行手记.v2-2.png`。若长图分段，每段使用该段第一张原页的页码。压缩包名为 `旅行手记.v2.zip`，包内图片和单独下载同名。

默认 200 DPI。文字和透明背景可选 PNG，照片和扫描件可选 JPG 或 WebP 并调整质量。增大 DPI 会增加像素，原扫描件中缺失的细节无法恢复。打开加密文档需要正确的密码和可提取权限。

## 请求与存储

![从登录上传、按需预览到排队、渲染和下载的流程](flow.svg)

[流程图源文件](flow.mmd)

| 路径 | 方法与用途 |
| --- | --- |
| `/api/temp-files` | POST 批量登记，按 `client_request_id` 和每项的 `client_key` 识别重复请求。首个允许的用途为 `pdf_to_image` |
| `/api/temp-files/:id` | GET 查询本人原件的上传进度，DELETE 删除未被占用的原件 |
| `/api/temp-files/:id/content` | PUT 使用 `Content-Range`、`X-Chunk-SHA256` 和末片的 `X-File-SHA256`。GET 和 HEAD 仅允许访问已完成的成品，支持 Range |
| `/api/pdf/to_image/inspect` | POST 解析原件，返回页数、裁剪框尺寸和旋转角度。密码通过标准输入交给 qpdf |
| `/api/pdf/to_image/thumbnails/:id/:page` | GET 读取指定页缩略图 |
| `/api/pdf/to_image/preview` | POST 计算布局、像素、顺序和分段 |
| `/api/pdf/to_image/exports` | POST 提交并返回 202，GET 查询本人导出记录和待处理数量 |
| `/api/pdf/to_image/exports/:id` | GET 查看进度与结果，DELETE 删除已结束的记录和文件 |
| `/api/pdf/to_image/exports/:id/cancel` | POST 取消待处理任务，运行中的任务在停止后释放名额 |

所有接口复用网站账号会话。写请求校验浏览器来源和 CSRF 令牌。用户指定的文件名用于显示和导出命名，服务端按账号和随机 ID 存储。查询、预览、取消和下载均重新核对归属。原件和未完成的结果没有静态下载地址。

**每人最多 1,000 个待处理导出。** 一次提交占一个名额，无论生成多少张图。排队和运行都计数，任务结束就释放。满额后新请求收到 429 和 `PDF_TO_IMAGE_QUEUE_FULL`，其他账号不受影响。相同账号用相同请求 ID 和参数重发可查回原记录。页面会刷新可提交状态，保留已选页面。

临时文件和转换清单写入磁盘，使用原子重命名发布结果。单个后端实例管理等待队列，各账号轮流获得执行机会。无需增加数据库表。重启时已完成的记录仍可下载，未完成的任务标记为中断，清除半成品。

## 容量和保留时间

| 项目 | 示例配置 |
| --- | --- |
| 单个 PDF | 2 GiB、10,000 页，分片 16 MiB。上传未完成保留 24 小时 |
| 画质 | 36 至 1,200 DPI。每张最多 10 亿像素。PNG 最长边 500,000，JPG 65,500，WebP 16,383 像素 |
| 原件 | 默认保留 2 小时，最长 24 小时。最后一个引用它的导出结束时重新计时。选「转换后删除原件」会同时删除解锁副本和预览 |
| 结果 | 导出结束后保留 24 小时。到期立即停止新访问，每 10 分钟清理一次，启动时补清理 |
| 执行 | 2 个导出进程槽位和 1 个预览槽位。单次工具调用最多 900 秒 |

这些值是配置上限。单页超出上限时需要手动调整格式或分辨率。渲染按最终尺寸分块处理，用磁盘保存中间像素。10 亿像素的透明 PNG 编码前约需 4 GB 中间空间，还需预留成品和 ZIP 的空间。将两个数据目录放在同一受配额保护的数据卷上，避免转换占用系统盘。后端会在启动时检查两个目录的文件系统是否相同。

## 部署与验证

1. 使用支持 Landlock ABI 3 及以上、seccomp 的 Linux。安装 `poppler-utils`、`qpdf`、`libvips-tools`、`util-linux`、Fontconfig 和中文字体。在启用了 AppArmor 的系统上，部署前检查 qpdf 的配置是否允许读取私有原件目录及写入其预览子目录。临时 PDF 使用经过校验的 `.pdf` 扩展名。使用系统工具时 `tools_root` 留空。在 x86-64 发布目录内提供 qpdf 和 vips 时，目录内需有 `usr/bin` 和 `usr/lib/x86_64-linux-gnu`。
2. 将下方编译的启动器安装到 `sandbox_path`，与后端一起交付。使用普通服务账号，保留 `NoNewPrivileges`。启动器仅给工具必要的程序、字体、库、指定原件的读取权限以及当前任务目录的读写权限，禁止创建网络套接字。若系统不支持该沙箱，停止启用模块。
3. 参考 [配置示例](../../../config/config_example.yaml) 设置 `temp_files` 和 `pdf_to_image`。两个目录分别由服务账号持有，权限 0700，与静态站点、WebDAV、文件分享、说明书和网页托管存储分离。两个开关均默认关闭。
4. 在前端代理安装 [专用配置](../../../config/nginx/pdf_to_image_locations.conf)。若前置网关终止 TLS，在可信网关到前端这一跳沿用站点已有的协议和来源 IP 映射。两份网关模板均包含专用路径。确认分片可通过所有入口，保留原始 Host、端口及请求来源，禁止缓存。
5. 验证配置、工具和隔离测试后启用两个开关。确认 `/api/site/bootstrap` 返回 `modules.pdf_to_image=true`，匿名访问导出列表应被拒绝。回滚前等任务结束，保留未过期的原件、清单和结果目录，恢复上一个版本和对应代理配置。

```sh
export HS_PDF_SANDBOX="$PWD/pdf-render-sandbox"
cc -Wall -Wextra -Werror -O2 deploy/pi/pdf-render-sandbox.c -o "$HS_PDF_SANDBOX"
HS_PDF_LONG_TEST=1 go test -v ./domain/service/pdftoimage -run '^TestLongPNG$'
go test -race ./domain/service/tempfiles ./domain/service/pdftoimage ./api/pdftoimage
# 仅在专用测试库运行，账号集成套件会重建测试库内的表
go test -race ./api/accounts -run '^TestHTTPPDFToImage$'
cd front_vue
npm run test:frontend
VUE_APP_API_BASE_URL=/ npm run build
npm run test:pdf-to-image-browser
```

带渲染的测试依赖 `HS_PDF_SANDBOX`，私有工具目录由 `HS_PDF_TOOLS` 指定。HTTP 集成测试需配置 `ACCOUNTS_HTTP_TEST_DSN` 指向独立的 `home_server_accounts_http_test_*` 合成数据库。浏览器测试使用 Playwright、Chromium 和本地合成响应，可指定 `CHROME_BIN`。真实上传和像素校验由后端测试覆盖。
