# Web UI の手動更新とロールバック

通常の GitHub 配布では、Web UI は Board Server に組み込まれています。このページは署名付き ZIP で Web UI を個別に運用する既存環境向けです。[GitHub Releases で更新する](native-releases.md)

Web UI を Board Server と別に更新できます。オーナーが、信頼する配布元の Ed25519 公開鍵をホストに指定します。署名が正しく、API バージョンが互換の ZIP だけを管理画面で適用できます。

## パッケージ作成

配布担当者は Ed25519 の秘密鍵を別途管理してください。以下は用意した PEM 鍵でビルド結果を署名するコマンドです。

```sh
pnpm install --frozen-lockfile
pnpm run build
go run ./apps/board-server/cmd/webpackage -version 1.0.0 \
  -key /path/to/web-signing-private.pem -out mindplane-web-1.0.0.zip
```

ZIP と `.sig` を配布します。秘密鍵は配布物や Git リポジトリに含めません。

## 適用

```sh
go run . -ui-release-key /path/to/web-signing-public.pem
```

**Web 更新** から ZIP と署名を指定します。ホストが検証している間に、既存の UI は引き続き利用できます。適用すると次の読み込みから新しい版になります。**直前の版に戻す** を押すと以前の UI を再び有効にできます。

既定のインストール先はボードファイルと同じディレクトリ内の `web-releases/` です。`-ui-releases` で指定を変えられます。UI 更新の版の切り替えはボードの保存データと独立しています。

Board Server と AI アダプターには、個別の署名・更新手順があります。[Board Server とアダプターの更新](native-releases.md)
