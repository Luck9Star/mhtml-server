# mhtml HTTP 服务端：方案（只是方案，没有写代码、没有建仓库）

日期：2026-12-31（北京时间）。核对对象：mhtml v0.8.0（`/tmp/mdtools/mhtml`，二进制 sha256 `dea974e0…615615b`，与之前审计一致），上游源码 `/workspace/mhtml-audit/src`（停在 tag v0.8.0，提交 a85b456）。

---

## 0. 结论和推荐（先看这里）

**推荐路线 A：用 Go 写一个服务壳，每个请求启动一次 mhtml 进程（标准输入传 Markdown，标准输出拿 HTML），固定带 `--no-config --no-unsafe-html`。mhtml 二进制在编译时按平台嵌进 Go 程序（go:embed），版本和 SHA-256 写死在代码里，启动时校验。**

理由：

1. **每次启动一个进程的代价很小，实测过。** 用测试文件 `enterprise-test.md`（6.4 KB，含 2 个 Mermaid 图）跑 20 次：一次转换 p50 28.9 ms、p95 33.0 ms，其中光启动进程（`--version`）只要 p50 0.8 ms，约占 3%。每个 mhtml 进程内存峰值约 16 MiB。8 核机器上 8 个并发时约 246 次/秒，延迟基本不变。换成进程内渲染最多省下这 0.8 ms 左右，对这个场景不值得为此去维护一个 fork。
2. **Ethan 熟悉 Go**，主项目 devops-golang 也是 Go，维护起来顺手。
3. **不用 fork，跟上游的分叉成本接近零。** 上游很活跃：2026-10-15 建库到 12-30 共 81 个提交、12 个版本，全部由作者 doggy8088 一人提交。而且 v0.8.0 之后 main 上又改了 `src/page.rs`、`assets/enhance.js`、`assets/mermaid.js`。fork 之后每次同步都要处理冲突；路线 A 升级只是换一个二进制、改一个版本号和哈希。
4. **进程隔离更安全。** mhtml 万一崩溃或吃内存，只影响那一个请求，服务本身不受影响，也方便按进程设超时后直接杀掉。

**需要说明的第三种做法（A 和 B 之间）：不 fork，另起一个 Rust 仓库，把 crates.io 上的 `mhtml` 库（MIT，0.8.0，`default-features = false` 可去掉命令行部分）当依赖，在进程内渲染，加 axum。** 它同时拿到 B 的“单文件、进程内”和 A 的“不用维护 fork”。如果 Ethan 更看重单文件、不想在 Go 程序里再塞一个别的程序，这是比 B 更好的选择。缺点是要写 Rust（Ethan 不熟），而且库的接口在 0.x 阶段可能变。

**路线 B（fork 上游加 `server` 子命令）不推荐**：性能收益小，却要长期跟着一个更新很快、目前只有作者一人提交的上游走。

**外置主题的安全结论（两条路线一样）：** 审计发现主题里的 `footer.html`、`header.html`、`page.html` 中的 `<script>` 会原样进入页面。所以服务端**只接受“服务端预先登记的主题目录里的主题名”**，不接受客户端给路径；**请求里内联的主题只允许 CSS，不允许任何 HTML 模板**。`unsafe_html` 永远关闭，接口里不提供这个开关。

**需要 Ethan 决定的事：** 见第 7 节（路线、mhtml 打包方式、仓库名、归属、许可证、是否允许内联 CSS、要不要鉴权、安装包种类）。

---

## 1. 核实过的事实

### 1.1 mhtml 命令行

- `mhtml --help` 写明：`<markdown> | mhtml [OPTIONS]`，以及 `cat a.md | mhtml - -`，即 `-` 作输入表示标准输入，`-` 作输出表示标准输出。实测可用。
- 输出约定（帮助原文）：成功退出码 0，输出到 `-` 时标准输出正好是一份 HTML；失败退出码 1，标准错误里是 `Error: …`；参数错误退出码 2。不成对的 `**` 会在标准错误里打 `warning: line N: …`，只有加 `--check` 才会因此退出 1。
- 和接口有关的参数：`--theme <NAME|PATH>`、`--css <FILE|URL>`（可重复；URL 会生成 `<link>`，所以服务端不能开放）、`--title`、`--lang`、`--toc`、`--toc-title`（默认 Contents）、`--no-highlight`、`--no-math`、`--no-mermaid`、`--no-enhance`、`--content-only`、`--unsafe-html`、隐藏参数 `--no-unsafe-html`、`--config`、`--no-config`、`--base`、`--check`。
- Mermaid：默认开启，但**只有文档里真的有 mermaid 代码块时**才把渲染器（Ondine，`assets/ondine/all.generated.wasm` 约 1.48 MB）嵌进页面。实测测试文件输出 2,072,762 字节，加 `--no-mermaid` 后 96,353 字节。
- 数学公式：默认开启，转成 MathML，不需要 JavaScript 和字体；`--no-math` 关闭。
- lang：`--lang`，不给时如果是中日韩文字会自动判断，否则为 en。
- 配置文件：默认会读 `~/.config/mhtml/config.toml`，里面可以设 `unsafe_html = true`。所以服务端必须带 `--no-config`，并且显式加 `--no-unsafe-html`。

### 1.2 主题目录格式

- 主题是一个文件夹，最少只要 `style.css`（叠加在内置样式之后）。可选：`page.html`、`header.html`、`footer.html`、`elements/*.html`。文件夹里出现不认识的 `.css`/`.html` 文件会报错。
- `--theme` 的值：不带斜杠的名字去配置目录旁的 `themes/<名字>/` 找；带 `/` 或 `\` 的当作路径。**这意味着如果把客户端传来的字符串直接交给 `--theme`，就可能读到任意目录**，所以服务端只能接受登记过的名字，再由服务端换成绝对路径。
- 自定义主题的名字不能和内置主题重名（`auto`、`light`、`dark`、`airmail`、`majolica`、`night-market`），否则报错。enterprise 不冲突。
- `style.css` 里的 `</style>` 会被 mhtml 转义成 `<\/style`（`src/style.rs` 的 `escape_style`），审计也实测过。但 `footer.html` 等模板里的脚本不会被清理（审计结论）。
- enterprise 主题 `/workspace/mhtml-themes/enterprise/style.css`（14,900 字节）只有 CSS，没有 `url(`、没有 `@import`、没有 `<script`，适合直接作为内置主题。

### 1.3 源码结构、许可证、依赖

- `Cargo.toml`：`license = "MIT"`，同时有 `[lib]`（`src/lib.rs`）和 `[[bin]]`。库的入口是 `mhtml::to_html(markdown, &options)`，`Options` 里有 `theme`、`lang`、`toc`、`toc_title`、`math`、`mermaid`、`unsafe_html` 等字段，`Theme::from_dir` 和 `Theme::from_files` 可以从目录或内存里的文件内容构造主题，`CssSource::Inline` 可以传内联 CSS。`cli` 特性默认开启，`cargo check --no-default-features` 在上游 CI 里专门检查库不依赖 clap、toml 等。**所以进程内调用是可行的，而且不必 fork。**
- 许可证文件：MIT，版权 “Copyright © 2026 Will 保哥”。GitHub 识别为 MIT。crates.io 上 `mhtml` 0.8.0 也标 MIT。
- 主要依赖：pulldown-cmark 0.13、ammonia 4.2（HTML 清理）、syntect 5.3 + two-face、latex2mathml、clap 等。之前的 cargo-audit 结果见 `/workspace/mhtml-audit/cargo-audit.txt`。
- 内嵌的第三方：Mermaid 渲染用的 Ondine，`assets/ondine/LICENSE` 是 MIT。再分发 mhtml 二进制时也要带上它的许可声明。
- 线程安全：源码里的全局状态只有只读缓存（`LazyLock`：内置主题、默认模板、语法高亮表），没有可变全局状态，`to_html` 每次调用互不相关。可以认为能在多线程里同时调用；这一点没有专门做并发压力测试。

### 1.4 上游活跃度和发布方式

- 仓库：https://github.com/doggy8088/mhtml ，2026-10-15 创建，7 星，2 个 fork，未归档。
- 提交：共 81 个，全部是 doggy8088；按月：10 月 32、11 月 14、12 月 35。
- 版本：v0.1.0（10-15）到 v0.8.0（12-30 18:19 北京时间），两个半月 12 个版本。
- 外部贡献：只有 1 个 PR，#1 “Keep generated heading IDs unique”，由 maximillions-dev 在 12-29 23:17（北京时间）提出，到现在仍是 open，没有评论也没有评审。没有 issue。**所以目前看不出作者是否接受外部 PR，不能假设会接受。**
- 发布 CI：`.github/workflows/release.yml` 是手写的，**没有用 cargo-dist**。推 `v*` 标签后构建 6 个目标：macOS arm64/x64、Linux x64/arm64（musl 静态）、Windows x64/arm64，产物是 `.gz` 加 `.sha256`，发到 GitHub Release，再用 OIDC 发布 npm `mhtml-cli` 和 crates.io。之前审计发现 Release 没有 GitHub artifact attestation，tag 和提交没有签名。
- v0.8.0 之后 main 领先 6 个提交，其中 `src/page.rs`、`assets/enhance.js`、`assets/mermaid.js` 有小改动，说明渲染结果可能随版本变化，更要固定版本。

### 1.5 实测性能（本机 8 核 x86_64，Linux；脚本在 `/workspace/mhtml-server-plan/bench/`）

命令形式：`mhtml - - --no-config --no-unsafe-html --toc --toc-title 目录 --theme /workspace/mhtml-themes/enterprise < enterprise-test.md`，每项先预热 3 次再跑 20 次。内存是子进程峰值常驻内存（RSS）。

| 场景 | p50 | p95 | 内存峰值 | 输出大小 |
|---|---|---|---|---|
| 测试文件，enterprise 主题，含 Mermaid | 28.9 ms | 33.0 ms | 16.0 MiB | 2,072,762 B |
| 同上，加 `--no-mermaid` | 22.2 ms | 25.5 ms | 16.0 MiB | 96,353 B |
| 测试文件，文件进文件出 | 30.5 ms | 34.4 ms | 16.0 MiB | 2,072,762 B |
| 测试文件，默认主题 | 28.3 ms | 30.1 ms | 16.0 MiB | 2,060,437 B |
| 极小文件（`# hi`） | 1.3 ms | 1.5 ms | 16.0 MiB | 29,537 B |
| `--version`（只算启动） | 0.8 ms | 0.9 ms | — | — |

并发（Python 线程池同时发起，每个请求一个进程）：

| 并发数 | 含 Mermaid 吞吐 | p50 / p95 | 不含 Mermaid 吞吐 | p50 / p95 |
|---|---|---|---|---|
| 1 | 32.5 次/秒 | 30.1 / 34.2 ms | 46.3 次/秒 | 20.9 / 23.5 ms |
| 2 | 66.8 次/秒 | 29.3 / 34.1 ms | 88.3 次/秒 | 21.7 / 25.5 ms |
| 4 | 130.5 次/秒 | 29.6 / 32.6 ms | 178.7 次/秒 | 22.0 / 23.7 ms |
| 8 | 245.8 次/秒 | 30.2 / 39.9 ms | 340.8 次/秒 | 22.3 / 26.0 ms |
| 16 | 237.9 次/秒 | 64.8 / 89.9 ms | 335.9 次/秒 | 45.8 / 67.4 ms |

解读：并发到 8（等于核数）之前吞吐线性上升、延迟不变；超过核数后延迟翻倍。所以并发上限默认设成 CPU 核数比较合适。进程内渲染省掉的只是每次约 0.8 ms 的启动和管道传输，属于估算，没有实测进程内版本。注意这台机器同时有别的任务在跑，数字会有小幅波动。

---

## 2. 路线 A：Go 服务壳调用 mhtml 二进制

### 2.1 做法

- Go 用 `net/http`（或 chi）提供接口。每个渲染请求：检查参数 → 组装参数列表 → `exec.CommandContext` 启动 mhtml，标准输入写入 Markdown，读标准输出和标准错误。
- 固定参数：`mhtml - - --no-config --no-unsafe-html`，再按请求加 `--theme <服务端算出的绝对路径或内置名>`、`--toc`、`--toc-title`、`--lang`、`--no-mermaid`、`--no-math` 等。参数用列表传递，不经过 shell，不存在命令注入。
- 子进程环境变量清空后只给最少的几项（比如 `TMPDIR`），并设置一个专用的空 HOME，双保险避免读到配置文件。
- 工作目录设为一个空的临时目录，避免相对路径主题或 CSS 被意外找到。
- 外置主题：客户端只能传名字；服务端在启动时扫描登记目录，把名字映射到绝对路径。名字只允许 `[a-z0-9][a-z0-9_-]{0,63}`。
- enterprise 作为内置主题：编译时用 go:embed 把 `style.css` 放进程序，启动时释放到临时目录，或者放进登记目录。

### 2.2 mhtml 怎么打包（三选一，推荐第一种）

| 方式 | 优点 | 缺点 |
|---|---|---|
| **编译时嵌入（go:embed），推荐** | 用户拿到一个文件就能跑，不用联网；版本完全固定 | 每个平台的发布包要嵌入对应平台的 mhtml；Go 程序大约增加 6.5 MB（Linux x64 解压后大小）；交叉编译时要先准备好各平台的 mhtml |
| 安装时下载 | Go 程序小 | 安装要联网；下载环节要校验；离线环境不能用 |
| 用户自己装 | 最简单 | 版本不可控，用户装的版本不同输出可能不同；要在启动时检查 `mhtml --version` |

嵌入的具体做法：发布流程先下载上游 v0.8.0 各平台的 `.gz`，按写死的 SHA-256 校验，解压后放到 `internal/mhtmlbin/bin/<os>_<arch>/mhtml[.exe]`，再用构建标签（build tag）只嵌入当前平台那一个。启动时把嵌入的二进制释放到缓存目录（文件名带版本和哈希），再次校验 SHA-256，然后执行。

固定版本和校验：

- 代码里写死 `MHTML_VERSION = "0.8.0"` 和 6 个平台的哈希。上游 `.gz` 的 SHA-256（来自 Release 附件 digest）：
  - linux-x64 `cfedc1ee4406dbacbb681de1d910068b5924f907e00a46536a6b6f9b05f369bc`
  - linux-arm64 `7a83d186a1a8b18b982536b2fe0e7dbfc9a2e0282f0ff83a49349ba53c9b0f0e`
  - darwin-x64 `0e812ba15bf4ffb28c6b467462f3eb6a3129885999688e75fa951083caf34f66`
  - darwin-arm64 `84e34a3a1e192a874a206ff6f8b16d415f0a82314364c6e483a4f6b239f7ec81`
  - win32-x64 `1b7b38f4cd0a0832d5e6fad7876d13eee6d7654878adf779090b255359857fc2`
  - win32-arm64 `7c57b7d20a13107dc0f492964bc7f589723fab186b3b0114681ed1c67d9c513a`
  - 解压后的 linux-x64 二进制：`dea974e07d14d8439a6488d9a129bc4facf99a81c1d6edbd604e9d737615615b`
- 注意：上游的 `.sha256` 文件和二进制来自同一个 Release，只能防下载损坏，不能防 Release 被替换。所以以我们仓库里写死的哈希为准，升级时人工核对。
- 启动时执行 `mhtml --version`，和写死的版本不一致就拒绝启动（`/readyz` 失败）。
- 升级上游：改版本号和哈希 → 用测试文件重新生成 HTML 对比差异 → 发新版本。

### 2.3 MIT 许可怎么处理

MIT 要求：在软件的所有副本或重要部分中，保留版权声明和许可声明。我们的发布包里会包含 mhtml 二进制，属于再分发，所以：

- 仓库放 `third_party/mhtml/LICENSE`（原样复制上游 LICENSE）和 `third_party/mhtml/ondine-LICENSE`。
- 每个发布压缩包、Docker 镜像、deb/rpm/msi 里都带上这两个文件，并在我们的 README 或 `THIRD_PARTY_NOTICES.md` 里写明“包含 mhtml v0.8.0，MIT，版权 Will 保哥”。MIT 本身不要求 NOTICE 文件，但写一份清单最清楚。
- `GET /v1/version` 返回所用 mhtml 版本，方便追溯。
- 我们自己的代码可以选 MIT 或 Apache-2.0，两者都能和 MIT 的依赖一起分发。

---

## 3. 路线 B：fork doggy8088/mhtml，在 Rust 里加 `server` 子命令

### 3.1 做法

- fork 后在 `src/` 里加 `server` 子命令（比如 `mhtml server --listen 127.0.0.1:8080`），用 [axum](https://github.com/tokio-rs/axum) + tokio，直接调用库函数 `to_html`，放进 `tokio::task::spawn_blocking`，避免阻塞异步线程。
- 渲染在进程内完成，不用启动进程，也不用释放嵌入的二进制。
- 因为库已经公开，**同样的效果可以不 fork 做到**（见第 0 节的第三种做法）：新仓库依赖 crates.io 的 `mhtml`，用 `Cargo.lock` 固定版本。

### 3.2 同步上游和分叉成本

- 同步方式：定期 `git fetch upstream && git merge upstream/main`（或 rebase）。只要改动集中在新文件（`src/server/...`）并且只在 `cli.rs` 加一个子命令分支，冲突会比较少；但如果上游重构 CLI 或 Options，就要跟着改。
- 分叉成本：上游两个半月发了 12 个版本，而且 v0.8.0 之后还在改页面和脚本资源。每次上游发版都要合并、跑测试、对比输出。fork 还要自己维护发布流程。
- 向上游提 PR：可以提，比如把 server 做成可选特性 `server`，默认不编译，这样不影响命令行用户。但目前唯一的外部 PR #1 从 12-29 起一直没有回应，**无法判断作者是否愿意接收服务端功能**。服务端还会引入 axum、tokio 等一批新依赖，作者可能不想要。建议先开 issue 问作者，再决定。

### 3.3 构建矩阵

- 沿用上游的 6 个目标即可：`aarch64-apple-darwin`、`x86_64-apple-darwin`、`x86_64-unknown-linux-musl`、`aarch64-unknown-linux-musl`、`x86_64-pc-windows-msvc`、`aarch64-pc-windows-msvc`。
- 或者改用 [cargo-dist](https://github.com/axodotdev/cargo-dist)，由它生成发布流程、安装脚本和校验和。

---

## 4. 两条路线逐项对比

| 方面 | A：Go 壳 + mhtml 进程 | B：fork + Rust server |
|---|---|---|
| 并发和性能 | 每请求一个进程。实测 p50 28.9 ms，其中启动约 0.8 ms；8 并发约 246 次/秒；每进程约 16 MiB | 进程内渲染，省约 0.8 ms 启动和管道复制（估算）；内存更省一点 |
| 故障隔离 | mhtml 崩溃、卡死只影响单个请求，超时可直接杀进程 | 渲染里若 panic，`panic = "abort"` 会让整个服务退出（上游 release 配置是 `panic = "abort"`）；需要确认库不会 panic |
| 语言 | Go，Ethan 熟悉 | Rust，Ethan 不熟 |
| 跟上游 | 换二进制 + 改哈希 | 合并上游，处理冲突 |
| 部署 | 一个文件（嵌入 mhtml） | 一个文件 |
| 安全边界 | 多一层进程隔离；参数只能通过命令行传 | 同一进程；可以直接用库接口传内联 CSS 和内存主题 |
| 维护成本 | 低 | 中到高 |

### 4.1 安全（两条路线都要做）

- **请求体大小上限**：Markdown 默认最多 2 MiB（可配置）；multipart 整体上限略大一点，比如 2.5 MiB；内联 CSS 最多 256 KiB。超过返回 413。用 `http.MaxBytesReader` 实现。
- **超时**：读请求头 5 秒、读请求体 15 秒、渲染 10 秒、写响应 30 秒、空闲连接 60 秒。渲染超时就杀掉子进程，返回 504。
- **并发上限**：同时运行的 mhtml 进程数默认等于 CPU 核数；排队等待超过一定时间（比如 5 秒）返回 503，并带 `Retry-After`。
- **限流**：按客户端 IP 做令牌桶（比如每秒 10 次、突发 20 次），超过返回 429，带 `Retry-After`。放在反向代理上做也可以。
- **强制关闭 unsafe_html**：固定 `--no-config --no-unsafe-html`；接口不提供 unsafe_html 参数；清空子进程环境。
- **外置主题路径穿越**：只接受登记名字，正则限制字符，拒绝 `/`、`\`、`..`；解析后用真实路径检查仍在登记目录内，拒绝指向目录外的符号链接。
- **外置主题脚本注入**：登记目录里的主题由管理员放置，视为可信；但仍建议启动时检查主题里的 HTML 模板是否含 `<script`、`on*=` 等，发现就拒绝加载或打警告。**请求里内联的主题只允许 CSS**：拒绝 `<` 字符（挡住 `</style>` 提前结束和 `<script`），拒绝 `@import`，`url(` 只允许 `data:image/`，拒绝 `expression(`、`behavior:`、`-moz-binding`。
- **不开放 `--css` 的 URL 形式**，避免页面引用外部样式。Markdown 里的远程图片地址 mhtml 会保留，这是内容本身的行为，在文档里说明。
- **Mermaid 约 2 MB**：`mermaid` 参数默认 `auto`（和 mhtml 一样，有图才嵌入），可以设 `false` 关闭；响应加 `Content-Length`，可选 gzip。
- **鉴权**：默认只监听 `127.0.0.1`；如果要对外开放，加可选的 Bearer Token（配置文件或环境变量），并放在 HTTPS 反向代理后面。
- 响应头：`X-Content-Type-Options: nosniff`；HTML 响应可加 `Content-Security-Policy`，但 mhtml 页面自带内联脚本，CSP 需要允许内联脚本，效果有限，可以先不加。

### 4.2 部署

- **单文件**：一个可执行文件，加可选配置（命令行参数或环境变量：监听地址、登记主题目录、各种上限）。
- **Docker**：多阶段构建，最终镜像用 `gcr.io/distroless/static-debian12`（或 scratch），以非 root 用户运行，只读文件系统，临时目录挂 tmpfs。路线 A 嵌入 mhtml 后不需要在镜像里另外安装。
- **systemd**：一个简单的 service，`DynamicUser=yes`、`ProtectSystem=strict`、`PrivateTmp=yes`、`NoNewPrivileges=yes`，监听本机地址。

### 4.3 CI 发布

- 路线 A 用 [GoReleaser](https://goreleaser.com/)：一次配置生成 Windows/macOS/Linux 的 x64 和 arm64 包。
  - 压缩包：Windows 用 zip，macOS 和 Linux 用 tar.gz。
  - Linux 安装包：deb 和 rpm（GoReleaser 内置 nfpms）。
  - macOS：tar.gz，另可选 Homebrew tap（formula 放在单独的 tap 仓库）。签名和公证需要 Apple 开发者账号，前期可以不做。
  - Windows：zip 起步；msi 需要 WiX，可放到后期。Windows 二进制签名需要证书，前期可以不做。
  - 校验和：`checksums.txt`（SHA-256）。
  - 签名和来源证明：[GitHub artifact attestations](https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds)（`actions/attest-build-provenance`，用户用 `gh attestation verify` 验证），或 [cosign](https://docs.sigstore.dev/) 无密钥签名 checksums 文件。推荐先用 GitHub attestation，不需要保管密钥。
  - Docker 镜像推到 ghcr.io，多架构（amd64、arm64）。
- 路线 B 用 cargo-dist 或沿用上游手写流程，目标同上。
- 触发：推 `v*` 标签。先跑测试，再构建，再发布。

---

## 5. HTTP API 协议草案

完整骨架见同目录 `openapi.yaml`（OpenAPI 3.1）。

### 5.1 端点

| 方法 | 路径 | 用途 |
|---|---|---|
| POST | `/v1/render` | Markdown 转单文件 HTML |
| GET | `/v1/themes` | 列出可用主题（内置 + 登记的外置主题） |
| GET | `/v1/version` | 服务版本、所用 mhtml 版本及其 SHA-256、API 版本 |
| GET | `/healthz` | 进程活着就返回 200 |
| GET | `/readyz` | mhtml 可用且版本匹配、主题目录可读才返回 200，否则 503 |

### 5.2 请求格式

1. `application/json`：`{"markdown": "# 标题", "options": {...}}`。
2. `multipart/form-data`：`file` 字段放 .md 文件；其他参数可以作为普通字段，也可以放一个 JSON 字段 `options`；可选 `theme_css` 字段放内联 CSS 文件。上传的文件只在内存或临时目录里处理，用完删除，文件名不参与任何路径。
3. `text/markdown`（也接受 `text/plain`）：请求体就是 Markdown 原文，参数放在查询字符串里，例如 `POST /v1/render?theme=enterprise&toc=true&toc_title=目录`。

不支持的 Content-Type 返回 415。

### 5.3 参数

| 参数 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `theme` | string | `auto` | 内置：`auto`、`light`、`dark`、`airmail`、`majolica`、`night-market`、`enterprise`；或登记的外置主题名。不接受路径 |
| `theme_css` | string | 无 | 内联 CSS，只允许 CSS，受 4.1 的限制，最多 256 KiB。叠加在 `theme` 之后 |
| `toc` | bool | false | 生成目录 |
| `toc_title` | string | `Contents` | 目录标题，最多 100 字 |
| `lang` | string | 自动 | `<html lang>`，需符合 BCP 47 的简单形式，如 `zh-CN` |
| `mermaid` | `auto`/`true`/`false` | `auto` | `false` 等于 `--no-mermaid`；`true` 与 `auto` 行为相同（mhtml 只在有图时嵌入） |
| `math` | bool | true | false 等于 `--no-math` |
| `highlight` | bool | true | false 等于 `--no-highlight` |
| `enhance` | bool | true | false 等于 `--no-enhance` |
| `title` | string | 自动 | 页面标题 |
| `output` | `html`/`json` | `html` | `html` 直接返回 HTML；`json` 返回 `{"html": "...", "warnings": [...], "meta": {...}}` |
| `filename` | string | 无 | 设置后响应带 `Content-Disposition: attachment`，用于下载 |

没有 `unsafe_html`、`css_url`、`config` 参数；传了未知参数返回 400。

JSON 输出示例：

```json
{
  "html": "<!doctype html>...",
  "warnings": [{"line": 12, "message": "unpaired **"}],
  "meta": {"theme": "enterprise", "mhtml_version": "0.8.0", "bytes": 2072762, "mermaid_embedded": true}
}
```

警告来自 mhtml 标准错误里的 `warning: line N: …`。

### 5.4 错误格式

按 [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) 返回 `application/problem+json`：

```json
{
  "type": "https://github.com/Luck9Star/mhtml-server/problems/unknown-theme",
  "title": "Unknown theme",
  "status": 422,
  "detail": "theme 'foo' is not a built-in or registered theme",
  "instance": "/v1/render",
  "request_id": "01J..."
}
```

`type` 里的地址只是标识，不要求真的能打开；仓库建好后换成实际地址。

### 5.5 状态码

| 状态码 | 情况 |
|---|---|
| 200 | 成功 |
| 400 | 请求格式错误：JSON 解析失败、multipart 缺 `file`、参数类型不对、未知参数、参数冲突 |
| 401 | 开启鉴权后缺少或错误的令牌 |
| 404 | 路径不存在 |
| 405 | 方法不对 |
| 413 | 请求体或内联 CSS 超过上限 |
| 415 | Content-Type 不支持，或 Markdown 不是 UTF-8 |
| 422 | 格式正确但内容不能处理：主题不存在、`lang` 不合法、内联 CSS 违反安全规则、mhtml 报错（退出码 1） |
| 429 | 超过限流，带 `Retry-After` |
| 500 | 服务内部错误 |
| 503 | 并发已满且排队超时，或服务未就绪，带 `Retry-After` |
| 504 | 渲染超时 |

### 5.6 版本策略

- 路径带主版本 `/v1`。
- `/v1` 内只做兼容性增加：新增端点、新增可选参数、响应里新增字段。客户端应忽略不认识的字段。
- 不兼容的修改（删字段、改含义、改默认值）放到 `/v2`。
- 废弃：响应加 `Deprecation` 头（RFC 9745）和 `Sunset` 头（RFC 8594），并在文档说明。
- 服务版本和 API 版本分开：服务用语义化版本（semver），API 只看路径里的 `v1`。
- mhtml 版本升级可能改变输出的 HTML 字节，这不算 API 不兼容，但会写进 CHANGELOG，`/v1/version` 能查到。
- 每个响应带 `X-Request-Id`。

---

## 6. 分阶段计划

| 阶段 | 内容 | 完成标准 |
|---|---|---|
| M0 定方案 | Ethan 确认路线和第 7 节的选项；API 草案定稿 | 方案确认 |
| M1 最小可用 | 建仓库；`POST /v1/render` 支持三种请求格式；固定参数调 mhtml；`/healthz`、`/readyz`、`/v1/version`；enterprise 内置 | 用测试文件请求，输出与命令行直接运行逐字节一致 |
| M2 主题与安全 | `GET /v1/themes`、登记主题目录、内联 CSS 及安全检查、大小上限、超时、并发上限、限流、错误格式 | 针对路径穿越、脚本注入、超大请求的测试全部通过 |
| M3 发布 | GoReleaser：6 个平台、zip/tar.gz、deb/rpm、checksums、attestation；Docker 多架构镜像；systemd 示例 | 在 Linux 和 Windows 上实际下载安装并请求一次 |
| M4 文档与完善 | README（中英）、API 文档页、THIRD_PARTY_NOTICES、可选鉴权、macOS Homebrew、Windows msi | Ethan 审阅后决定是否公开发布 |

每个阶段都走分支 + PR，不直接推 main。

---

## 7. 需要 Ethan 决定的选项

1. **路线**：A（Go 壳，推荐）／第三种做法（独立 Rust 仓库依赖 mhtml 库，不 fork）／B（fork 上游）。
2. **mhtml 打包**（路线 A）：编译时嵌入（推荐）／安装时下载／用户自己装。
3. **仓库名**：`mhtml-server`／`mhtml-httpd`／`md2html-server`。注意 crates.io 和 npm 上的名字是否冲突与本项目无关，除非以后要发布包。
4. **归属**：Luck9Star 个人账号（推荐，简单）／某个组织（Luck9Star 公开所属的组织列表为空）。
5. **许可证**：MIT（和上游一致，最简单）／Apache-2.0（多了专利授权条款，也能包含 MIT 的 mhtml，但要保留 mhtml 的 MIT 声明）。
6. **内联 CSS（`theme_css`）**：第一版就支持（带安全检查）／第一版只支持登记主题，内联以后再加。
7. **鉴权**：默认不需要（只监听本机）／第一版就加可选 Bearer Token。
8. **安装包**：先只发 zip/tar.gz + deb/rpm（推荐）／同时做 msi、pkg、Homebrew。
9. **是否先问上游作者**：如果考虑 B，先开 issue 问是否愿意接收 server 功能（需要 Ethan 同意才能发）。

---

## 8. 参考链接

- 上游仓库：https://github.com/doggy8088/mhtml
- 上游 v0.8.0 Release：https://github.com/doggy8088/mhtml/releases/tag/v0.8.0
- 上游外部 PR #1：https://github.com/doggy8088/mhtml/pull/1
- crates.io 上的 mhtml：https://crates.io/crates/mhtml
- axum：https://github.com/tokio-rs/axum
- GoReleaser：https://goreleaser.com/
- cargo-dist：https://github.com/axodotdev/cargo-dist
- RFC 9457（Problem Details）：https://www.rfc-editor.org/rfc/rfc9457
- RFC 9745（Deprecation 头）：https://www.rfc-editor.org/rfc/rfc9745
- RFC 8594（Sunset 头）：https://www.rfc-editor.org/rfc/rfc8594
- GitHub artifact attestations：https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds
- OpenAPI 3.1：https://spec.openapis.org/oas/v3.1.0
- 之前的审计记录：`/workspace/mhtml-audit/SUMMARY.md`
