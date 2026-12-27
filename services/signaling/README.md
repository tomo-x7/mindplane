# Mindplane シグナリングとゲスト Web UI

Cloudflare Worker が静的なゲスト Web UI を配信し、SQLite-backed Durable Objects が WebRTC の Offer と Answer を転送します。ボード、チャット、AI 認証情報の通信はホストとゲストの DataChannel を通ります。

## GitHub Release から配信する

`vX.Y.Z` タグを push すると、GitHub Actions が本体と Web UI をビルドして Release に添付します。公開後は、同じ Release の `mindplane-web.zip` を SHA-256 で照合し、同じタグのシグナリング Worker と一緒に自動でデプロイします。Actions は Wrangler が返したカスタムドメイン `https://mindplane.tomo-x.win` で、配信された UI とシグナリング経路を確認します。

最初のタグを push する前に、GitHub Environment の `cloudflare-production` に以下を設定してください。

| 種類 | 名前 | 設定値 |
| --- | --- | --- |
| 変数 | `CLOUDFLARE_ACCOUNT_ID` | デプロイ先の Cloudflare アカウント ID |
| Secret | `CLOUDFLARE_API_TOKEN` | 対象アカウントの Workers Scripts 編集権限と、カスタムドメインを設定するゾーンの Workers Routes 編集権限を持つ API トークン |
| Secret | `MINDPLANE_SIGNAL_CREATE_TOKEN` | ルーム作成に使う24〜256文字のランダム値。ホスト側でも同じ値を設定 |

`tomo-x.win` はデプロイ先と同じ Cloudflare アカウントで管理してください。[wrangler.jsonc](wrangler.jsonc) が `mindplane.tomo-x.win` を `mindplane-signaling` のカスタムドメインとして登録します。ホストの `-signaling` と `-guest-web` には両方とも `https://mindplane.tomo-x.win` を指定します。既存の招待リンクを引き続き使えるよう、同じアカウントの `workers.dev` サブドメインも有効にしてください。

別のオリジンでゲスト UI を配信する場合は、Cloudflare Worker の変数 `GUEST_ORIGINS` に許可するオリジンをコンマ区切りで加えます。ホストとゲストのルーム資格情報は別々で、ルームを閉じると保存された接続情報を消去します。

## 手動またはローカルで確認する

リポジトリルートから実行します。開発用の秘密設定は Cloudflare の `.dev.vars` を使えます。手動で公開運用する場合は Wrangler の `--secrets-file` または Cloudflare の Worker シークレットで `CREATE_TOKEN` を設定します。

```sh
pnpm install --frozen-lockfile
pnpm run build
pnpm run test:signaling
pnpm dlx wrangler@4.177.0 deploy --config services/signaling/wrangler.jsonc --dry-run
```
