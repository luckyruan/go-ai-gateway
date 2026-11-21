# Go AI Gateway / Agent 开放平台

2026-10-04 已补 SSE 刷新、响应超限检测、默认模型保留扩展字段、重定向限制及回归测试；6 个顶层测试、vet、build 通过，未运行真实数据库/Redis/模型或 Docker，详见 [完善记录与验收](docs/06-完善记录与验收.md)。文本接口兼容不等于完整多模态兼容，用量审计也不是账务系统。

这是一个 OpenAI-compatible AI 流量入口：客户端只管理一个 API Key，网关负责认证、Redis 分布式限流、模型供应商路由、熔断与故障转移、SSE 转发、Token 用量审计和 Prometheus 指标。项目还实现两轮工具调用 Agent，可安全调用白名单工具。

默认 Compose 使用内置 Mock 模型，因此不需要购买模型额度也能完整演示；修改 `PROVIDERS_JSON` 即可接入任意 OpenAI-compatible 服务。

## 快速启动

```bash
docker compose up -d --build
```

普通对话：

```bash
curl http://localhost:8091/v1/chat/completions \
  -H "Authorization: Bearer sk-local-demo" \
  -H "Content-Type: application/json" \
  -d '{"model":"mock-chat","messages":[{"role":"user","content":"你好"}]}'
```

Agent 工具调用：

```bash
curl http://localhost:8091/v1/agent/run \
  -H "Authorization: Bearer sk-local-demo" \
  -H "Content-Type: application/json" \
  -d '{"model":"mock-chat","messages":[{"role":"user","content":"现在上海时间是多少？"}]}'
```

管理接口使用 `X-Admin-Key: local-admin-key`：`GET /admin/providers`、`GET /admin/usage`。指标位于 `/metrics`。

详细材料：[架构文档](docs/01-项目介绍与架构.md)和[完善记录与验收](docs/06-完善记录与验收.md)。
