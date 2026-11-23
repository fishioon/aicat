# 公开文件

静态文件使用同一个网关监听器，默认端口是 9981。先创建专用发布目录，再在 `aicat.yaml` 中配置对应的绝对路径。配置随应用启动读取。

```yaml
gateway:
  addr: 127.0.0.1:9981
  publicFiles:
    directory: /absolute/path/to/public
```

文件服务只处理请求标识为 `ai.cat` 的 `/public/`。反向代理连接到 AICat 的监听地址并把 HTTP authority 设置为 `ai.cat`。本地可以用 `curl -H 'Host: ai.cat' http://127.0.0.1:9981/public/report-a7f3/` 访问示例目录，无需设置 DNS。通过 AICat HTTP 代理访问 `http://ai.cat/` 也能识别应用入口。

将一次交付的所有产物写入该目录下的唯一子目录。网页入口使用 `index.html`，子文件保持相对路径。文件写完后再发送链接。公网入口由反向代理定义，发布目录只放获准对外共享的产物。

浏览器在独立来源的沙盒中运行已发布的网页脚本。脚本可读取公开子资源，AICat 的本机 API 和 MCP 继续沿用原有访问限制。

用无界面进程验证 HTML、子资源、代理转发和访问限制。脚本使用隔离 Home 和独立端口，并保留报告和日志。

```sh
mkdir -p build/public-files
CGO_ENABLED=0 python3 scripts/proxy-go.py build -tags nogui -o build/public-files/aicat-cli ./cmd/aicat
python3 e2e/public-files.py --binary build/public-files/aicat-cli --output build/public-files
```
