# 账号质量检测

后台的「账号质量检测」（`/admin/account-quality`）原生集成了
[CPA 降智测试插件](https://github.com/zyxzjyzjj/cpa-testgptiq-plugin) 的糖果题、模型指纹、两种鹈鹕绘画和 SIWC 检测。
不需要安装 CPA 插件二进制，也不依赖 CPA 的第三方商店。原来的「连接测试」及其定时计划继续独立工作。

## 使用

1. 选择账号，填写模型 ID；候选列表沿用该账号可用的模型，支持手动输入别名。
2. 设置测试次数、推理强度、上下文和总超时。模型指纹另有挑战并发和最低置信度设置，绘画可选择原版动画或多合一 SVG。点击参数区的 **保存配置** 可独立保存，不会立即发起测试；新配置默认关闭定时测试。需要后台巡检时勾选「启用定时测试」，设置间隔后保存。
3. 按需开启「确认失败后暂停该账号调用」，设置连续失败次数。点击当前账号测试，或勾选账号后批量测试。
4. 定时检测使用同一份配置。已保存的配置会自动回填；可在下方列表点「编辑配置」选择其他记录，上方「保存配置」更新该记录。重复保存不新增计划；「新建配置」才另存一条。每账号最多 20 条，关闭定时的配置也保留。
5. 在历史详情查看回答、实际报告的 Token、耗时、指纹排名及挑战样本。鹈鹕需要人工复核；人工判定未通过且该次测试开启了自动暂停，才会暂停账号。
6. 可以取消当前/所选账号的测试。通过「恢复账号调用」或原账号管理中的明确启用调度操作解除质量暂停；诊断复测通过不会自动恢复。

计划保存在 PostgreSQL 中，页面关闭后继续执行。修改或删除计划会取消它的旧任务。
页面轮询不会覆盖正在编辑的设置，切换账号和检测类型时分别保留未保存草稿。批量保存复用目标账号唯一的同类配置，有多条时提示单独选择，避免重复建立或覆盖错误的计划。批量操作逐账号报告成功或错误，不把部分成功显示为全部成功。

## 判定和暂停边界

| 测试 | 自动判定 | 暂停条件 |
| --- | --- | --- |
| 糖果题 | 沿用插件的启发式：最终文本包含独立数字 `21` | 同一任务连续答错达到配置次数 |
| 模型指纹 | 所有挑战有效、达到置信度，且请求对应的实际映射模型在参考库中，才比较归因结果 | 连续出现满足上述条件的模型不匹配 |
| 鹈鹕绘画 | 只提取画面，等待人工判定 | 明确的人工未通过判定；不以生成了 HTML/SVG 作为质量通过 |
| SIWC | 独立授权凭据的 Responses 检测 | 仅结构化 `subscription_sharing_user_not_eligible`，并达到失败确认次数 |

超时、取消、限流、额度不足、认证异常、不完整响应、工具调用、低置信度、未知模型别名及不支持的通道均不作为质量失败。
常规通道仍沿用原生连接测试的认证/额度健康处理，例如 401 和 429 的既有错误或冷却规则；SIWC 的错误不会写坏主 OAuth 通道的健康状态。

糖果题不能证明模型身份，模型指纹也有概率误差。建议先用手动测试检查实际回答，再为适当的账号启用自动暂停。

暂停作用于**被测逻辑账号 ID**：设置 `schedulable=false` 并写入 `extra.quality_pause`，后续调度拒绝使用该账号。
不会停用分组、用户 API Key、其他账号或影子账号的母账号。Spark 影子账号保留原有凭据和配额分区语义。
已经发出的普通请求可完成；Agent Identity 现有 WebSocket 连接会被失效。
恢复仅针对仍处于 active 状态且确由质量检测暂停的账号，不清除其他错误、到期时间、配额或冷却限制。

结果证据、暂停和调度器 outbox 在一个事务中提交，提交后才刷新共享调度快照。
暂停前重新核对账号身份及母账号身份；修改模型映射、代理、API Key 或账号身份后，旧测试不能继续暂停账号。
可识别稳定主体的 JWT 常规刷新不会误判为换号；无法识别主体的 opaque Token 若在测试中变化，保守地取消自动暂停。
人工复核也使用原测试身份；有更新测试或已更换身份时，仅保留复核结果。

## 协议兼容

测试固定到所选账号，复用原生连接测试的地址验证、模型映射、代理、鉴权、TLS 指纹及已有 OpenAI 插件传输。
不会通过业务 API Key 随机选到另一个账号，也不会把别名重复映射。

| 通道 | 行为 |
| --- | --- |
| OpenAI OAuth / Agent Identity | 自动上下文使用原插件完整 Codex 首轮上下文；保留宿主的鉴权及客户端身份头 |
| OpenAI API Key / Responses / Chat Completions | 使用对应原生协议发送测试提示；完整 Codex 模式仅支持 OpenAI OAuth |
| Anthropic OAuth / API Key / Bedrock / Vertex 及模型路由平台 | 使用 Messages 或其原生适配；Bedrock 在签名前替换测试正文 |
| Gemini OAuth / API Key / Antigravity | 使用原生生成请求，按模型家族转换推理档位/预算；思考文本不参与答案判定 |
| 多协议供应商 | 沿用账号选择的协议；无法实际发送测试正文时报告不支持 |
| TypeSafe / 合成 UI 测试账号 / 媒体专用端点 | 不生成虚假的文本测试通过结果 |

「模型默认」不覆盖上游推理配置。选择具体档位时，Claude 使用项目原有模型能力表，旧模型使用预算，Gemini 使用项目现有 thinkingLevel/thinkingBudget 规则。
不支持的档位明确报告不支持；第三方代理若不接受某参数，显示请求异常，不据此暂停账号。
新模型或特殊平台仍需在实际部署的代理和账号配置下做手动验收。

Claude 参数参考：[Effort](https://platform.claude.com/docs/en/build-with-claude/effort)、[Extended thinking](https://platform.claude.com/docs/en/build-with-claude/extended-thinking)。

### SIWC 凭据

SIWC 检测只使用该账号 `credentials.siwc` 中经授权取得的 `access_token`、`refresh_token` 和 `client_id`，不会拿外层 Codex OAuth Token 冒充 SIWC。
可以通过现有账号凭据更新/导入接口保存该嵌套对象。页面只报告绑定状态，质量检测 API 不返回 Token。
影子账号从母账号读取绑定状态，但暂停只作用于所选逻辑账号。

此功能包含检测，不新增 SIWC 登录绑定流程或 Token 刷新器。凭据到期需要通过原有授权来源更新；未绑定、过期或额度不足均为诊断状态。
这与原插件依赖宿主提供 SIWC 绑定/刷新能力的边界一致。

## 持久化和资源控制

- 新增迁移 `253_account_quality_evaluations.sql`，与现有账号表做外键关联，不改写既有凭据、连接计划或业务配置。
- 每账号最多一个排队/运行任务，多实例通过 PostgreSQL `FOR UPDATE SKIP LOCKED` 和租约领取。进程异常后，过期任务记为中断，不推断失败。
- 每节点最多 4 个账号任务、8 个上游请求；单账号挑战并发还受账号并发及原 Redis 并发槽限制。运行任务总超时 30–1800 秒。
- 流式读取有体积限制，不缓存完整 SSE。绘图最多 256 KiB、指纹单样本最多 64 KB、糖果回答保存有上限。
- 每种测试保留最近 20 条结束记录，并保护当前暂停证据。页面列表读取独立的轻量摘要，详情才加载绘画、回答和样本。
- Token 缺失显示「未报告」；只报告了部分请求的用量会明确标注，不将未知当作测得的零。
- 预览使用无同源权限的 iframe sandbox、净化后的内容及禁止外部资源的 CSP，默认不执行脚本。用户明确播放时才允许隔离框架内的脚本。

受限管理密钥的权限分为 `accounts.quality.read`、`accounts.quality.manage` 和全局题目元数据权限 `accounts.quality.metadata`。
账号读写另按账号/分组/平台/类型范围核验，不能通过别人的 run ID 或 plan ID 越权。

## 升级及验证

使用项目原有流程构建前后端、备份数据库并升级，新版本启动时自动执行增量迁移。
升级后原有账号不会自动建立质量计划；只运行管理员实际保存且启用的计划。
回滚应用前先关闭质量计划并取消运行任务。已经暂停的账号需明确恢复；降级后仍保留 `schedulable=false`，不会意外放行。

新增用例覆盖判定、异常、并发执行中的 panic、确认次数、单次模型映射、SIWC 隔离、输出截断、协议适配、账号权限、页面保存设置和预览隔离。
PostgreSQL 集成用例覆盖排队互斥、证据回滚、取消、身份变化、人工复核原子性、计划修订和租约恢复，复用项目现有 Docker 测试环境：

```sh
cd backend
go test -tags unit ./internal/service ./internal/server/routes ./internal/pkg/accountquality/... -run 'Test(Quality|Candy|Diagnostics|Drawing|Fingerprint|CancellationAndLimits)'
go test -tags integration ./internal/repository -run TestAccountQuality
cd ../frontend
pnpm exec vitest run src/utils/__tests__/accountQualityPreview.spec.ts src/views/admin/__tests__/AccountQualityView.spec.ts
pnpm build
```

原始题目、上下文与检测代码的 MIT 授权保存在 `backend/internal/pkg/accountquality/LICENSE.upstream`，指纹参考数据的独立 MIT 授权保存在 `fingerprint/data/LICENSE`。
