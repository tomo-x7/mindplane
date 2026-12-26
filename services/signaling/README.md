# Mindplane シグナリング

Cloudflare Workers と SQLite-backed Durable Objects で、WebRTC の Offer と Answer を転送します。ボード、チャット、AI 認証情報の通信はホストとゲストの DataChannel を通ります。

`wrangler.toml` で Worker 名とゲスト Web UI の許可オリジンを設定します。Worker 側の `CREATE_TOKEN` と Board Server 側の `MINDPLANE_SIGNAL_CREATE_TOKEN` に同じ強いランダム値を設定し、Worker をデプロイします。

```sh
cd services/signaling
npx wrangler secret put CREATE_TOKEN
npx wrangler deploy
```

`GUEST_ORIGINS` は、ブラウザからシグナリングを使う静的 UI のオリジンです。複数指定するときはコンマで区切ります。ホストとゲストのルーム資格情報は別々で、ルームを閉じると保存された接続情報を消去します。

ローカルのテストはリポジトリルートから実行できます。

```sh
npm run test:signaling
```
