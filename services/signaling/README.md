# Mindplane シグナリングとゲスト Web UI

Cloudflare Worker が静的なゲスト Web UI を配信し、SQLite-backed Durable Objects が WebRTC の Offer と Answer を転送します。ボード、チャット、AI 認証情報の通信はホストとゲストの DataChannel を通ります。

## GitHub Release から配信する

`vX.Y.Z` タグを push すると、GitHub Actions が本体と Web UI をビルドして Release に添付します。Cloudflare 配信を有効にした場合は、公開された同じ Release の `mindplane-web.zip` を SHA-256 で照合し、同じタグのシグナリング Worker と一緒にデプロイします。Actions は Cloudflare が返した `workers.dev` の URL で、配信された UI とシグナリング経路を確認します。

GitHub のリポジトリ変数 `CLOUDFLARE_DEPLOY_ENABLED` を `true` に設定します。GitHub Environment の `cloudflare-production` に以下を設定してください。

| 種類 | 名前 | 設定値 |
| --- | --- | --- |
| 変数 | `CLOUDFLARE_ACCOUNT_ID` | デプロイ先の Cloudflare アカウント ID |
| Secret | `CLOUDFLARE_API_TOKEN` | 対象アカウントの Workers Scripts 編集権限を持つ API トークン |
| Secret | `MINDPLANE_SIGNAL_CREATE_TOKEN` | ルーム作成に使う24〜256文字のランダム値。ホスト側でも同じ値を設定 |

Cloudflare アカウントで `workers.dev` のサブドメインを有効にしてください。Worker 名は [wrangler.toml](wrangler.toml) の `mindplane-signaling` です。ホストの `-signaling` と `-guest-web` に、Actions の実行サマリーに表示された同じ URL を指定できます。

別のオリジンでゲスト UI を配信する場合は、Cloudflare Worker の変数 `GUEST_ORIGINS` に許可するオリジンをコンマ区切りで加えます。ホストとゲストのルーム資格情報は別々で、ルームを閉じると保存された接続情報を消去します。

## 手動またはローカルで確認する

リポジトリルートから実行します。開発用の秘密設定は Cloudflare の `.dev.vars` を使えます。手動で公開運用する場合は Wrangler の `--secrets-file` または Cloudflare の Worker シークレットで `CREATE_TOKEN` を設定します。

```sh
npm ci
npm run build
npm run test:signaling
npm exec --yes --package=wrangler@4.177.0 -- wrangler deploy --config services/signaling/wrangler.toml --dry-run
```
