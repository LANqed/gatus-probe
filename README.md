# Gatus Probe

轻量 Linux 服务器探针，适合 Alpine/Debian。单二进制 Agent，读取 `/proc` 和 `statfs`，不依赖 Docker、Node 或 Python。

## 功能

- CPU 使用率
- Load 1/5/15
- 内存使用率
- 根分区磁盘使用率
- Uptime
- OS/架构
- 本地 `/health` 与 `/api/metrics`
- 可选推送到 Gatus external endpoint
- Web 前端静态资源嵌入 Go 二进制

Gatus 支持 external/push-based endpoint，Agent 可以定时 POST 成功/失败状态。参见 Gatus external endpoint 文档。

## 配置

环境变量见 `example.env`。

`GATUS_ENDPOINT_KEY` 使用 Gatus external endpoint 的 key；`GATUS_TOKEN` 是该 endpoint 的 token。

启动：

```sh
PROBE_NAME=HK-LXC-NAT-8 \
GATUS_URL=https://status.example.com \
GATUS_ENDPOINT_KEY=Servers_HK-LXC-NAT-8 \
GATUS_TOKEN='your-token' \
/opt/gatus-probe
```

本地访问：

```sh
curl http://127.0.0.1:9090/health
curl http://127.0.0.1:9090/api/metrics
```

## Gatus 配置示例

```yaml
endpoints:
  - name: HK-LXC-NAT-8
    group: Servers
    type: EXTERNAL
    interval: 30s
    conditions:
      - "[CONNECTED] == true"
```

不同 Gatus 版本的 external endpoint token/URL 格式可能不同，请以你的 Gatus 版本文档为准。
