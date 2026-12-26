# Board Server とアダプターの更新

Board Server、Web UI、外部 AI アダプターを個別に更新できます。Board Server とアダプターは、対象 OS・CPU 向けの単体実行ファイルをパッケージ化します。実行ファイルの上限は 120 MiB です。ホストは、指定した Ed25519 公開鍵で ZIP と実行ファイルのマニフェストを検証し、互換の版を登録します。ベンダーが提供する CLI は各公式手順で導入し、AI 設定の `command` に指定できます。[Web UI の更新](web-releases.md)

## 初回起動

ビルド済みの Web UI を用意し、自分の環境の実行ファイルと公開鍵で初版を登録します。

```sh
npm ci
npm run build
go build -o mindplane .
go build -o mindplane-release ./apps/board-server/cmd/mindplane-release

./mindplane-release install -root data/native-releases \
  -key /path/to/native-public.pem -archive mindplane-server-1.0.0.zip

./mindplane-release run -root data/native-releases -key /path/to/native-public.pem -- \
  -native-releases data/native-releases -native-release-key /path/to/native-public.pem
```

Windows ではビルド時と起動時のファイル名に `.exe` を付けます。既存環境は、Board Server の起動オプションに `-native-release-key` を追加すると Web から版を登録できます。Board Server の切り替えにランチャーを使う場合は、起動設定のコマンドを `mindplane-release run` に変更します。

## 管理画面

**本体・アダプター更新** で署名済み ZIP と `.sig` を指定します。登録した Board Server は次のランチャー起動から有効になります。アダプターは次の AI 実行から有効になります。ホストに直接配置した AI 設定ファイルには、使うアダプターのスロットを指定します。

```json
{ "type": "acp", "release": "adapter-example" }
```

**以前の版に戻す** には、対象のスロットに表示された戻し先の版を選びます。サーバーを起動できない場合も、ランチャーの `rollback` で直前の版に戻せます。

```sh
./mindplane-release rollback -root data/native-releases \
  -key /path/to/native-public.pem -slot board-server
```

## 配布用ファイルの作成

以下は対象環境と同じ OS・CPU で配布物を作成する例です。クロスビルドしたファイルには `-os` と `-arch` を指定します。対応する組み合わせは Windows、macOS、Linux の amd64 と arm64 です。アダプターには `-slot adapter-名前` を指定します。

```sh
./mindplane-release package -binary ./mindplane -version 1.0.0 \
  -slot board-server -key /path/to/native-private.pem -out mindplane-server-1.0.0.zip
```

ZIP と `.sig` を一緒に配布します。秘密鍵は配布担当者が管理し、ホストには公開鍵を設定します。

## バックアップと実行状況

ボード上部の **運用状況** で保存リビジョン、接続方式、稼働中の AI と直近の実行結果を確認できます。サーバーが直前の保存版を保持していれば、同じ画面から復旧用アーカイブを取得できます。
