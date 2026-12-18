# XFolder 免登录反馈

用户在客户端填写标题和正文，Worker 代为创建 [公开 Issue](https://github.com/xrf64668/XFolder/issues)。Issue 作者是令牌所属的 GitHub 账号，正文首行标明来源。用户不需要 GitHub 账号。只有维护者需要完成以下设置。

## 1. 创建 GitHub 令牌

1. 用仓库所有者账号打开 [Fine-grained personal access token](https://github.com/settings/personal-access-tokens/new)，名称可填 `XFolder Feedback`，设置过期时间和轮换提醒。
2. Resource owner 选 `xrf64668`，Repository access 选 **Only select repositories**，只选 **XFolder**。
3. Repository permissions 只添加 **Issues → Read and write**。保留 GitHub 自动添加的 Metadata 只读权限。生成令牌后只在下一步的密钥提示中输入，切勿提交到 Git、写入客户端或发给他人。

## 2. 部署到 Cloudflare

在仓库根目录执行以下命令。已用 Node.js 24 和 Wrangler 4 验证本地运行。首次登录需在浏览器授权，首次部署按提示设置 [workers.dev 子域名](https://developers.cloudflare.com/workers/configuration/routing/workers-dev/)。如账号内已有同名 Worker，请先确认它属于本项目，以免覆盖其他服务。

```sh
cd feedback
npx wrangler@4 login
npx wrangler@4 deploy
npx wrangler@4 secret put GITHUB_TOKEN
```

最后一条命令提示输入时粘贴令牌。也可以在 Cloudflare 控制台进入 **Workers & Pages → xfolder-feedback → Settings → Variables and Secrets**，新增类型为 **Secret** 的 `GITHUB_TOKEN` 并部署。不要将令牌放在普通变量里。[Cloudflare Secrets 文档](https://developers.cloudflare.com/workers/configuration/secrets/)

部署会输出形如 `https://xfolder-feedback.你的子域名.workers.dev` 的地址。打开该地址的 `/health` 路径，正常返回 `{"ready":true}`。这项检查只确认密钥和限流绑定已配置，不创建 Issue，也不验证令牌权限。

## 3. 启用客户端

[编辑 main 上的 endpoint.json](https://github.com/xrf64668/XFolder/edit/main/feedback/endpoint.json)，将 worker 的值改成部署输出的真实 HTTPS 地址。以下仅为格式示例，请替换 YOUR-SUBDOMAIN，不要添加 /feedback、参数或任何密钥。

```json
{"worker":"https://xfolder-feedback.YOUR-SUBDOMAIN.workers.dev"}
```

提交到 main，等 GitHub 的文件缓存刷新。v0.7.73 起客户端在点击提交时读取该公开配置，无需重新安装。客户端需能访问 GitHub Raw 或 GitHub API，以及配置的 workers.dev 地址。客户端只接受固定名称的 Worker，禁止重定向。将值改回空字符串可停用入口的提交功能。紧急停用时应同时在 Cloudflare 移除密钥或在 GitHub 撤销令牌。

在 XFolder 侧栏打开「意见反馈」，提交一条可以公开的反馈，核对返回的编号和 [Issues 列表](https://github.com/xrf64668/XFolder/issues)。若提交结果不确定，先检查列表，避免重复。

## 运行与维护

- 配置在 `wrangler.jsonc`。同一 Cloudflare 节点内每个 IP 每分钟最多 3 次请求，每个节点每分钟最多 12 次有效提交。这是 [按节点统计的近似限流](https://developers.cloudflare.com/workers/runtime-apis/bindings/rate-limit/)，无法完全阻止分布式滥用。若账号已有相同的限流命名空间编号，请改用未占用的编号。
- 公开接口仅允许在固定仓库创建问题或建议。请求最多 64 KiB，标题最多 120 字，正文最多 8000 字。Worker 不在 Issue 中附加客户端 IP，不转发客户端请求头。Cloudflare 处理请求时可见来源 IP。勿将反馈文本作为受信任的自动化指令。
- 令牌到期后重新运行 `npx wrangler@4 secret put GITHUB_TOKEN`。更新 Worker 代码后，在本目录运行 `node --test worker.test.mjs` 和 `npx wrangler@4 deploy`。测试模拟 GitHub，不产生公开内容。
