# GitHub Releases で更新する

Board Server と Web UI は一つの GitHub Release で配布します。配布用の実行ファイルは同じ版の Web UI を内蔵しているので、ランチャーで本体を切り替えると UI も一緒に切り替わります。静的ゲストサイト用の `mindplane-web.zip` も同じ Release に入ります。

## 初回導入と更新

対象 OS・CPU 用の `mindplane-release-<os>-<arch>` を GitHub Releases からダウンロードします。macOS と Linux ではランチャーに実行権限を付け、Windows ではファイル名の末尾に `.exe` を使います。以下の URL は、配布者を信頼できる公開 GitHub リポジトリに変更できます。

```sh
chmod +x ./mindplane-release
./mindplane-release update -repo https://github.com/tomo-x7/mindplane
./mindplane-release run -repo https://github.com/tomo-x7/mindplane
```

更新元は GitHub の最新の正式 Release です。最初の導入時などに対象を固定する場合は `update` に `-tag vX.Y.Z` を指定できます。GitHub が返すアセットの SHA-256 とサイズを照合し、OS・CPU・リリースタグ・パッケージ形式を確認します。公開リポジトリからの取得には署名鍵や GitHub トークンの設定が不要です。配布元のリポジトリで Release を公開できる人を信頼してください。

ブラウザーでは **アプリ更新** から更新を確認し、表示された版を登録できます。登録した本体と Web UI は次にランチャーで起動すると有効になります。オーナーが管理している既存の起動設定から GitHub の取得元を指定する場合は、Board Server に `-release-repo https://github.com/OWNER/REPO` を渡します。起動をランチャーで管理する場合は上の `run` コマンドを使います。

CLI から直前の版に戻す場合は以下を実行し、ランチャーで再起動します。

```sh
./mindplane-release rollback -repo https://github.com/tomo-x7/mindplane
```

リポジトリごとに保存先を分ける場合は、ランチャーの各コマンドに同じ `-root` を指定します。既存の署名付きの版も使い続ける移行期間は、ランチャーの `-key` に以前の公開鍵を指定できます。内蔵 Web UI へ移行する際は、以前の `-ui` と `-ui-release-key` を Board Server の起動設定から外します。

## アダプター

外部アダプターのアセットが同じ Release に含まれる場合は、同じ更新元からスロットを指定して取得できます。パッケージ化できるのは 120 MiB 以下の単体実行ファイルです。ベンダー提供の CLI は各公式手順で導入し、AI 設定の `command` に指定する方法も使えます。

```sh
./mindplane-release update -repo https://github.com/tomo-x7/mindplane -slot adapter-example
```

AI 設定は以下のようにスロットを参照します。アダプターを更新すると次の AI 実行から有効になります。

```json
{ "type": "acp", "release": "adapter-example" }
```

## 配布担当者向け

`vX.Y.Z` タグを push するか、そのタグの Release を GitHub で公開すると、GitHub Actions が六つの OS・CPU 向けの本体とランチャー、静的ホスティング向けの Web UI を一つの Release にまとめます。公開済みの Release には不足しているファイルを添付します。最新版のゲスト UI とシグナリングは同じ workflow が Cloudflare Worker へ自動で配信します。公開済みの配布物を修正する場合は新しいバージョンのタグを作ります。[Cloudflare の配信設定](../services/signaling/README.md)

独自の配布元でアダプターを追加する場合は、Release タグと同じバージョンで対応するアセットを用意します。アセット名は `mindplane-<slot>-<os>-<arch>.zip` です。

```sh
./mindplane-release package -binary ./adapter-example -version 1.2.3 \
  -slot adapter-example -out mindplane-adapter-example-linux-amd64.zip
```

## バックアップと実行状況

ボード上部の **運用状況** で保存リビジョン、接続方式、稼働中の AI と直近の実行結果を確認できます。サーバーが直前の保存版を保持していれば、同じ画面から復旧用アーカイブを取得できます。
