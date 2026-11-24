# 公开文件

静态文件使用同一个网关监听器，默认端口是 9981。先创建专用发布目录，再在 `aicat.yaml` 中配置对应的绝对路径。配置随应用启动读取。

```yaml
gateway:
  addr: 127.0.0.1:9981
  publicFiles:
    directory: /absolute/path/to/public
    baseURL: https://webox.tiny.yun/public/artifacts/
    loopbackPort: 19982
```

文件服务只处理请求标识为 `ai.cat` 的 `/public/`。反向代理连接到 AICat 的监听地址并把 HTTP authority 设置为 `ai.cat`。本地可以用 `curl -H 'Host: ai.cat' http://127.0.0.1:9981/public/report-a7f3/` 访问示例目录，无需设置 DNS。通过 AICat HTTP 代理访问 `http://ai.cat/` 也能识别应用入口。

`baseURL` 是与该目录对应的公网前缀，示例要求上游将 `/public/artifacts/` 映射到上述目录。可选的 `loopbackPort` 在本机单独提供静态文件，使 Serve 能把这个前缀代理到 `http://127.0.0.1:19982/public/`。配置公网前缀后，宿主按稳定 Room ID 创建子目录，在会话启动及恢复时提供 `resources.publish_dir` 和 `resources.publish_url`。受限员工会话只在可信渠道消息触发时得到自己制品目录的写权限。宿主提供的工作目录和 Skill 仍为只读。只配置 `directory` 时沿用原有静态文件服务。

将一次交付的所有产物写入本 Room 制品目录下不可预测的唯一子目录。网页入口使用 `index.html`，子文件保持相对路径。文件写完后再发送链接。公网入口由反向代理定义，发布目录只放获准对外共享的产物。

浏览器在独立来源的沙盒中运行已发布的网页脚本。脚本可读取公开子资源，AICat 的本机 API 和 MCP 继续沿用原有访问限制。

用无界面进程验证 HTML、子资源、代理转发和访问限制。脚本使用隔离 Home 和独立端口，并保留报告和日志。

```sh
mkdir -p build/public-files
CGO_ENABLED=0 python3 scripts/proxy-go.py build -tags nogui -o build/public-files/aicat-cli ./cmd/aicat
python3 e2e/public-files.py --binary build/public-files/aicat-cli --output build/public-files
```

受限 Room 的发布验收使用后台应用、真实 Codex 和合成渠道，检查两个 Room 及恢复后的同一会话回送的链接和网页正文。输出参数须为新目录。

```sh
node e2e/room-publication.cjs bin/aicat-e2e "$(command -v codex)" build/room-publication-check
```
