# Mindplane

人間とAIが無限キャンバスを共有する自己ホスト型ホワイトボードです。現段階のローカルボードでは、描画・図形・付箋・一時的なレーザーポインターを使えます。描画はボードサーバーが自動保存します。

## 起動

Go 1.26 と Node.js 22.12 以降が必要です。リポジトリのルートで実行します。

```sh
npm --prefix web ci
npm --prefix web run build
go run .
```

ブラウザで http://127.0.0.1:3000 を開きます。HTTP はループバック専用です。保存先は `data/board.json` です。`go run . -port 3001 -board path/to/board.json` で変更できます。Web UI は再ビルドすると反映されます。

別のタブで同じボードが更新された場合、古いリビジョンからの保存は競合になります。最新の状態で編集を再開するには、ボードを再読み込みしてください。

## 設計と進捗

最初の構成では、フレームワークなしで使える Quickdraw のスナップショットと変更通知を試しています。Quickdraw と Excalidraw はどちらも MIT ライセンスです。Quickdraw の Core は画面とキャンバスの座標変換やストアの差分を直接扱えます。Excalidraw は React のコンポーネントとして組み込み、変更通知とカスタム埋め込みを利用できます。[Quickdraw Core](https://github.com/quickdrawjs/quickdraw) ・ [Excalidraw API](https://docs.excalidraw.com/docs/@excalidraw/excalidraw/api/props/)

現在の保存用 JSON はこの検証用の形式です。SDK の実機比較、持ち運び用のファイル形式、Mermaid、AI連携、共同編集は子 Issue で追跡しています。

- [プロダクト構想](docs/product-concept.md)
- [実装方針](docs/implementation-plan.md)
- [実装と技術検証の Issue](https://github.com/tomo-x7/mindplane/issues/1)
