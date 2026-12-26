# オーナー認証

既定の `local` モードは直接のループバック HTTP 用です。`pairing` と `cloudflare-access` はオーナー認証を有効にします。ボード API はオーナー認証を確認し、ブラウザからの更新では設定済みの Origin を照合します。

## ペアリング

```sh
go run . -auth pairing
```

起動時に端末へ有効期限10分のコードを表示します。ブラウザでコードを入力するとその端末を登録できます。コードは1回限り有効です。認証済みのブラウザでは **端末管理** から新しいコードの発行と端末の失効を行えます。HTTP 専用のループバック設定以外では、HTTPS のオーナー用 Cookie を使用します。

端末セッションの有効期限は30日です。サーバーはトークンのハッシュをボードとは別の `owner-devices.json` に保存します。`-owner-devices` で場所を変更できます。端末を失効すると、その端末の認証済みイベントストリームも終了します。

## 直接 HTTPS

```sh
go run . -auth pairing -listen 0.0.0.0 -port 443 \
  -public-origin https://board.example.com \
  -tls-cert /path/to/fullchain.pem -tls-key /path/to/privkey.pem
```

証明書はブラウザから信頼されるものを使用してください。使用するポートには、OS が求める権限とネットワーク設定が必要です。

## Cloudflare Access または HTTPS リバースプロキシ

```sh
go run . -auth cloudflare-access -behind-tls-proxy \
  -public-origin https://board.example.com \
  -access-issuer https://my-team.cloudflareaccess.com \
  -access-audience APP_AUD \
  -access-owner owner@example.com
```

プロキシは外側の Host を維持し、Mindplane のループバックアドレスに転送します。Cloudflare Access 側でオーナーだけを通すポリシーを設定してください。Mindplane は `Cf-Access-Jwt-Assertion` の署名、発行者、対象アプリ、有効期限、オーナーのメールアドレスを照合します。Cloudflare Tunnel はネットワーク経路、Cloudflare Access は認証に使います。

ブラウザでのペアリング、再起動後の端末復元、失効を確認しました。直接 HTTPS ではクライアントによる証明書検証と匿名アクセスの拒否、ゲスト招待ではオーナー API と閲覧・編集権限の分離を確認しました。Cloudflare Access はローカルの署名付きテスト JWT で正しいクレームと拒否ケースを検証しています。[Cloudflare の JWT 検証手順](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/authorization-cookie/validating-json/)
