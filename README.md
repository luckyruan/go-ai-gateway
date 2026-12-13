# Go AI Gateway / Agent 开放平台

Go 实现的模型网关，提供兼容 OpenAI 格式的对话接口和两轮工具调用。默认使用内置 Mock 模型，可在本地体验会话和查时间工具。

## 功能

- 使用 API Key 认证，通过 Redis 按密钥限制请求频率。
- 按优先级选择模型供应商，支持故障切换和熔断。
- 转发 SSE 流式对话，将普通对话的 Token 用量写入 PostgreSQL。
- 执行白名单工具，并按 `tool_call_id` 将结果回填给模型。
- 通过 `/metrics` 暴露 Prometheus 指标。

## 快速启动

```bash
docker compose up -d --build
```

### 普通对话

```bash
curl http://localhost:8091/v1/chat/completions \
  -H "Authorization: Bearer sk-local-demo" \
  -H "Content-Type: application/json" \
  -d '{"model":"mock-chat","messages":[{"role":"user","content":"你好"}]}'
```

### Agent 工具调用

```bash
curl http://localhost:8091/v1/agent/run \
  -H "Authorization: Bearer sk-local-demo" \
  -H "Content-Type: application/json" \
  -d '{"model":"mock-chat","messages":[{"role":"user","content":"现在上海时间是多少？"}]}'
```

修改 `PROVIDERS_JSON` 可以配置兼容 OpenAI 会话格式的上游服务。

## 管理接口

使用请求头 `X-Admin-Key: local-admin-key` 访问 `GET /admin/providers` 查询供应商状态，或访问 `GET /admin/usage` 查询用量汇总。

详细设计见 [架构文档](docs/01-项目介绍与架构.md)。
