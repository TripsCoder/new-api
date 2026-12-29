# new-api 媒体插件

独立分支 `plugins` 只维护插件源码、测试和发布校验。宿主使用 Task Plugin API v1。官方内置插件由 new-api 自己维护。

## 外部请求

向 `POST /v1/videos` 发送 JSON，例如风浪渠道的 Seedance 2.6

```json
{
  "model": "doubao-seedance-2-6-261215",
  "prompt": "海面日出",
  "duration": 5,
  "resolution": "720p",
  "seed": 0,
  "generate_audio": false,
  "return_last_frame": true
}
```

基础字段和专有字段同级。调用方无需传 `extra`、模板 ID 或参数表。不同模型的参考素材格式及必填条件由对应插件定义。图片生成使用 `/v1/images/generations`，支持改图的插件按协议处理 `/v1/images/edits` 和 multipart 文件。

- 宿主管渠道、密钥、路由、任务、额度及价格。渠道选择插件和开放型号。已有渠道切换前核对模型标识和价格，特别是 XCM 的公开名 `MiniMax-H3` 对应供应商的 `minimax-h3`。
- 插件按型号识别字段，转换单位、别名及素材，生成上游请求并提取用量。未知普通字段默认不发送。必填项缺失、已知字段不合法或冲突时按插件规则报错。供应商决定账户权限、当次容量及实际生成结果。
- 新增上游能力时，在 `providers/<key>/` 更新支持的型号、字段处理、用量和用例。沿用同一协议的型号可复用已有实现。新增字段只有在插件明确支持后才生效。无需在宿主维护第二份模型参数映射。目录中的 discovery.json 仅供开发核对，未作为在线实时型号清单。

## 本地构建和打包

使用 Node.js 24 和目标宿主 checkout 的 Go 工具链，预先备好 Go 依赖。在本分支根目录执行

```powershell
node build.mjs fenglang_video
node build.mjs
node build.mjs --check
node --test acceptance.test.mjs
$env:GOARCH = 'amd64'
node release.mjs ../new-api fenglang_video
```

单插件构建只更新对应文件。完整构建同时生成 `dist/candidates.json`。最后一个命令会重新构建并测试全目录，在指定宿主的真实注册表中检查共存、路由和代表性请求，再单独输出 `releases/fenglang_video/<version>/plugin.js` 和 `manifest.json`。省略最后的插件 key 可打包全部。脚本不提交生成任务，不上传、启用或发布到远端。

每次修改发布内容要提升该插件版本。共享文件变化会影响包含它的插件，按实际发布范围分别升版。将 `releases.lock.json` 与源码一起提交到本分支，防止相同 key 和版本对应不同内容。该文件记录本地制品，线上激活状态以目标实例为准。

## 安装和回退

1. 在目标实例核对相同 key 的当前版本、启用状态、渠道开放模型、计价和在途任务。先在测试环境验证。上传的是单个 `plugin.js`，不要上传 ZIP、测试样例或清单。
2. 使用插件管理页，或向 `POST /api/plugin/task` 传入 JS 全文 `source` 与清单中的 SHA-256 `sourceSha256`。首次上传可能直接成为活动版本，按目标环境审慎操作。
3. 已有插件用 `POST /api/plugin/task/:key/activate` 指定 `version`，通过 `GET /api/plugin/task/runtime/status` 和实际渠道测试确认。出错时重新激活之前版本。保留旧版本供回退和历史任务使用。
