知卷 V0.9.3 免授权版（源码与构建说明）

> **下载 Windows 客户端**：[Zhijuan.exe（64 位，5.8 MB）](https://github.com/Jerry-306mse/zhijuan/releases/download/v0.9.3/Zhijuan.exe)　·　[Zhijuan_x86.exe（32 位，5.5 MB）](https://github.com/Jerry-306mse/zhijuan/releases/download/v0.9.3/Zhijuan_x86.exe)
>
> **Linux 服务端**：[zhijuan-server（5.8 MB）](https://github.com/Jerry-306mse/zhijuan/releases/download/v0.9.3/zhijuan-server)　·　**校验文件**：[SHA256SUMS](https://github.com/Jerry-306mse/zhijuan/releases/download/v0.9.3/SHA256SUMS)
>
> 全部产物见 [Releases v0.9.3](../../releases/tag/v0.9.3)。

本版本按“无登录、无授权码、无订阅校验”方式构建：打开软件即可使用，不需要账号、邮箱验证码、授权码或设备绑定。客户端保留统一 API 架构：普通教师只填写管理员提供的 HTTPS 阅卷服务地址；视觉模型供应商、模型名称和 API Key 均由管理员在服务端配置，不进入 EXE。

## 仓库结构

```
.
├── main_windows.go        # Windows 客户端入口与界面主循环
├── core.go / managed.go   # 评分流程、模型请求与结果解析
├── calibration.go         # 教师校准样例
├── server_linux.go        # Linux 阅卷服务端（仅监听 127.0.0.1:8787）
├── *_test.go              # 布局、回归、服务端自动化测试
├── build-noauth.sh        # 一次构建 Windows 64/32 位 + Linux 服务端
├── deployment/            # Nginx 限流、systemd、环境变量示例
└── V093_changes.txt       # 本版改动清单
```

## 获取可执行文件

仓库不提交二进制，构建产物请从上方链接或 **Releases** 下载，也可本地执行：

```sh
sh build-noauth.sh   # 需要 Go 1.23.2+
```

推送 / 合并到 `main` 时，GitHub Actions 会运行 `go test` 并交叉编译三份产物，可从对应运行的 Artifacts 下载。

功能保留：屏幕框选、截图粘贴、图片导入、连续框选阅卷、标准答案与评分细则左右布局、答案/细则图片保留与手动清除、大字复核、教师校准样例、评分说明与扣分理由、本地涂卡/规则评分。服务地址保存在“保存评分依据”对应的本机配置中。

重要变化与边界：
1. 完全删除客户端授权码、签名校验、订阅期限、安装编号和授权窗口；服务端也不再验证 Bearer 用户令牌。
2. 无授权意味着公网阅卷接口不再区分具体教师账号。任何能访问服务地址的人都可能发起请求；服务端以来源 IP 做每日额度桶，并设全局每日上限和并发上限。共享校园/单位出口 IP 的用户会共用 IP 额度；更换 IP 可能绕过单 IP 额度，因此全局额度和模型供应商消费上限必须同时设置。
3. 必须通过 HTTPS 反向代理对外提供服务；Go 服务只监听 127.0.0.1:8787。Nginx 配置包含 IP 速率限制，并把真实来源地址写入 X-Real-IP。不要直接暴露 8787 端口，不要记录请求正文。若部署在其他反向代理后，必须确保只有可信代理能访问本机服务并设置 X-Real-IP。
4. 由于取消账号与订阅，无法单独停用某位教师、设置个人订阅期限或按教师分别计费。管理员可停服务、调整全局/IP额度或轮换上游 API Key。
5. 服务端仅将评分请求转发给管理员配置的视觉模型；请求字段不允许客户端指定模型、上游地址或 API Key。调用前持久化扣减用量，失败或取消也可能计入；额度按 UTC 日期重置。每日次数不是精确金额预算，请另在模型供应商处设置费用上限。
6. 学生答案、标准答案和评分细则会发送到管理员服务器及其配置的模型服务商。请先遮挡姓名、学号等个人信息，并确认学校/家长/学生数据处理要求。服务端程序不主动保存试卷图片，但反向代理、系统日志和模型供应商的数据保留策略仍需管理员审查。

桌面端使用：
1. 启动 Zhijuan.exe。
2. 在窗口最上方“服务地址”输入管理员给出的 HTTPS 地址，例如 https://grader.example.com（不要带 /v1/grade）。
3. 点击“连接测试”。测试会发送一张空白图，调用一次模型并计入用量。
4. 设置满分、标准答案、评分细则和学生作答后，点击“单次识别并评分”或“开始持续阅卷”。
5. 点击“保存评分依据”会同时保存服务地址、满分、文字依据及参考图片。下次启动会恢复。
6. 如只使用本地涂卡/文字规则模式，不需要填写服务地址。

服务端部署（Linux x86-64）：
1. 在可信 Linux 服务器上构建，或使用 release-server/zhijuan-server。建立系统用户 zhijuan，并将程序安装到 /opt/zhijuan/zhijuan-server。
2. 将 deployment/service.env.example 复制到 /etc/zhijuan/service.env，设置权限 root:root、0600。填写 ZJ_UPSTREAM（HTTPS 模型接口）、ZJ_MODEL、ZJ_API_KEY。真实 API Key 只放服务器环境文件，不上传 GitHub、不放进 EXE。
3. 设置 ZJ_PER_IP_DAILY（默认50）、ZJ_TOTAL_DAILY（默认500）、ZJ_CONCURRENCY（默认2）。用量文件建议放在 /var/lib/zhijuan/usage.json。
4. 安装 deployment/zhijuan.service 到 /etc/systemd/system/zhijuan.service，执行 systemctl daemon-reload、systemctl enable --now zhijuan。检查本机 http://127.0.0.1:8787/health 返回 ok。
5. 在 Nginx 的 http {} 配置中加入 deployment/nginx-http.conf 的 limit_req_zone；将 deployment/nginx-location.conf 中两个 location 加入有效 TLS 证书的 HTTPS server {}。确认 DNS、证书、Nginx 限流和 X-Real-IP 设置正确，再 nginx -t && systemctl reload nginx。
6. 将服务地址（如 https://grader.example.com）填写到所有教师客户端。不要把 127.0.0.1:8787 暴露到公网。

构建（Go 1.23.2+）：
  sh build-noauth.sh
生成：
  release-user/Zhijuan.exe             Windows 64位
  release-user/Zhijuan_x86.exe         Windows 32位
  release-server/zhijuan-server       Linux x86-64 服务端

GitHub 上传注意：可以上传本源码、构建脚本、部署示例和客户端 EXE；不要上传真实 API Key、生产环境变量文件、学生试卷或含个人信息的测试图片。建议保留 .env.example，不要提交 service.env。该项目当前没有自动部署到你的服务器，也没有自动推送 GitHub。

本版本验收范围：以 Linux 自动化测试、Windows 32/64 位交叉编译为准。模拟模型测试只验证请求链路与返回解析，不代表真实视觉模型评分准确率；未在真实 Windows 桌面上完成 GUI 实机验收，也未替你部署公网服务。部署后必须先用无敏感信息的样例进行真实模型测试。
