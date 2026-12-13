# 红果短剧 Apple TV 版（真果鉴 / 火龙果短剧 增强版）

基于 SwiftUI + Go 核心 + MPVKit（libmpv）的 Apple TV（tvOS）原生短剧客户端，支持红果短剧及全站源播放。

本仓库在 [`lukaschan/guoapp-tvos`](https://github.com/lukaschan/guoapp-tvos) 基础上做了面向客厅大屏与跨端追剧的深度增强，核心解决**「手机红果看了什么，回家打开 Apple TV 直接接着看」**的问题。

---

## 上游项目与致谢

本项目遵循 **GNU GPLv3** 协议开源，严格保留上游架构与署名：

- **tvOS 原生客户端上游**：[`lukaschan/guoapp-tvos`](https://github.com/lukaschan/guoapp-tvos) — 提供 SwiftUI 界面、MPVKit（libmpv）CENC 加密解密播放、`fork/` 覆盖层与 tvOS 构建脚本。
- **Go 核心上游（Submodule）**：[`Xanerix/guoapp`](https://github.com/Xanerix/guoapp)（`upstream/native/`）— 提供多站源解析与 `DuanjuRequest` JSON 协议核心。
- **红果云端协议参考**：[`jycao2/hongguoTV`](https://github.com/jycao2/hongguoTV) 与 [`jiabenguiyin/hongguo-watch`](https://github.com/jiabenguiyin/hongguo-watch) — 参考了红果 Web Passport 扫码登录与云端观看历史/进度接口设计。

---

## 相比上游的重点改进

### 1. 手机 ↔ 电视观看历史双向同步（一次扫码长期登录）
- **客厅沙发全屏扫码**：全屏左右分栏 + `680×680` 超大高清二维码，3~5 米外沙发上直接扫码；二维码过期或失败时自动将焦点移至「刷新二维码」并叠加遮罩防误扫。
- **一次扫码长期在线**：登录 Cookie、`X-Tt-Token` 与独立绑定设备信息存入 tvOS **Keychain**（避开 Caches 被系统清理），重启或覆盖安装不掉线；设置页提供「立即同步」「切换账号」「退出登录」（退出保留本机记录）。
- **防串号与可靠合并**：引入会话代际号防切换/退出后旧请求污染；同时拉取 `read_progress/list/v1/` 与 `read_history/list/v1/` 合并去重，按真实观看时间戳合并防重看倒退；切集与退出播放时异步回传进度（单剧 60 秒限频 + `101144` 24 小时静默熔断）。

### 2. 推荐流个性化（带账号画像，且不影响公共接口）
- 仅在推荐流入口注入当前活跃红果账号态，让电视「推荐」页与手机/网页端保持一致的个性化推荐。
- 详情、搜索、片库、弹幕等公共接口继续使用游客设备；推荐流若遇到会话过期，自动停用并降级游客重拉，不会拖垮整个 App。

### 3. 追剧页大屏重构与集数筛选
- **大屏多列网格 + 按日期分组**：将原单排横滑改为铺满电视屏幕的多列 `LazyVGrid`，按最近观看日期（今天 / 昨天 / 具体日期）倒序分组。
- **集数筛选（默认「看过 2 集+」）**：顶部提供 `全部 / 看过 2 集+ / 看过 5 集+ / 看过 10 集+ / 看过 50 集+ / 看过 100 集+` 胶囊筛选，默认过滤掉只点开 1 集就划走的剧；若当前筛选无结果，空态提供一键「查看全部 N 部」按钮。
- 补齐 `.focusSection()`，避免稀疏日期行遥控器上下移动跳层。

### 4. 播放与弹幕体验增强
- **弹幕显示行数可调**：设置页新增 `1 / 2 / 3 / 4 / 6` 行选项弹窗（带占屏提示，不拦截左右跨栏焦点），渲染轨道严格限行不重叠。
- **新增 `1.10x` 播放倍速**：设置页与播放器内同步支持 `0.5x / 0.75x / 1.0x / 1.10x / 1.25x / 1.5x / 2.0x / 3.0x`。
- **快进/快退即时跟手**：按遥控器左右快进/快退 10 秒时立即乐观刷新进度条并闪现 `±10s` 轻提示，不再等待 1 秒轮询。

### 5. 10-foot 界面简化、视觉降噪与微交互
- **视觉降噪**：海报去掉默认黑底「N集」角标、进度条收细至 `4pt`；追剧页去掉冗长遥控器说明与重复日历图标；推荐页去掉常态「热播」角标并收紧元信息；设置页将低频技术项收纳进「系统 → 关于与高级」。
- **遥控器微交互**：海报焦点细高光 + 轻量 spring 回弹（尊重「减少动态效果」），焦点停留 120ms 防抖预取并自动取消已离开卡片的请求；追剧页缓存派生分组与按剧索引查询，消除主线程重复排序卡顿。

### 6. Apple TV 盒子 CPU / 内存 / 硬盘减负
- **CPU / GPU**：保持 `hwdec=videotoolbox` 硬解优先；推荐页氛围底改为 `96pt` 降采样图 + 离屏纹理缓存，消除全屏大图每帧实时模糊开销。
- **内存**：Go 核心启动设置 `debug.SetMemoryLimit(48MiB)` + `GOGC=50`；mpv 限制 `demuxer-max-bytes=24MiB` / `demuxer-max-back-bytes=8MiB`；海报内存缓存收紧至 `48MB` 并监听系统内存警告自动清空。
- **硬盘**：启动后后台静默清理超过 24 小时的 `tmp/` 临时文件，并对封面磁盘缓存执行 **7 天 TTL + 150MB LRU 上限** 裁剪（不动 Keychain 与观看进度）。

---

## 本地构建与安装

需要 macOS + Xcode（含 tvOS SDK）+ Go 环境。首次克隆必须带子模块：

```sh
git clone --recurse-submodules https://github.com/soap1112/guoapp-tvos.git
cd guoapp-tvos

# 构建全站源版（真果鉴，推荐）
python3 scripts/build_tvos.py --all-sources

# 或仅构建红果单源版（火龙果短剧）
python3 scripts/build_tvos.py
```

构建产物位于 `dist/tvos/`（未签名 IPA），可通过 [atvloadly](https://github.com/bitxeno/atvloadly) 或 Xcode 签名后安装到 Apple TV。

---

## 许可证

与上游保持一致，采用 **GNU General Public License v3.0 (GPL-3.0)** 开源，详见 [LICENSE](LICENSE)。
