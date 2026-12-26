# Mindplane

人間とAIが無限キャンバスを共有する自己ホスト型ホワイトボードです。ローカルボードでは図形や付箋を描き、Mermaid チャートを編集できます。チャットはサイドバーで作成し、ボード上にも配置できます。ボードサーバーが保存を担当します。

## 起動

Go 1.26 と Node.js 22.12 以降が必要です。リポジトリのルートで実行します。

```sh
npm --prefix web ci
npm --prefix web run build
go run .
```

ブラウザで http://127.0.0.1:3000 を開きます。HTTP はループバック専用です。保存先は `data/board.mindplane` です。`go run . -port 3001 -board path/to/board.mindplane` で変更できます。Web UI は再ビルドすると反映されます。

別のタブで同じボードが更新された場合、古いリビジョンからの保存は競合になります。最新の状態で編集を再開するには、ボードを再読み込みしてください。

## 設計と進捗

最初の構成では、フレームワークなしで使える Quickdraw のスナップショットと変更通知を試しています。Quickdraw と Excalidraw はどちらも MIT ライセンスです。Quickdraw の Core は画面とキャンバスの座標変換やストアの差分を直接扱えます。Excalidraw は React のコンポーネントとして組み込み、変更通知とカスタム埋め込みを利用できます。[Quickdraw Core](https://github.com/quickdrawjs/quickdraw) ・ [Excalidraw API](https://docs.excalidraw.com/docs/@excalidraw/excalidraw/api/props/)

ボードファイルは ZIP と JSON で、描画・添付・チャット・キャンバス上の表示位置をまとめて持ち運べます。保存済みボードは [ローカルのダウンロード経路](http://127.0.0.1:3000/api/board/archive) から取得できます。既存の `data/board.json` は、新しい既定ファイルがない場合に読み込みます。明示的に `.json` を保存先に指定すると JSON 形式で保存します。サーバーは保存時に直前の版を `.bak` に残し、元ファイルが破損した場合はバックアップから開きます。

サーバーはボードのリビジョンを単調に進め、競合した更新を拒否します。Quickdraw の描画の取り消し・やり直しは、編集中のタブ内で行う新しい更新として保存されます。SDK の実機比較、AI連携、共同編集は子 Issue で追跡しています。

## ボードの使い方

- **Mermaid** からチャートを追加し、図をダブルクリックしてソースを編集します。描画ツールでは図の上に注釈を描けます。チャートのタイトルをドラッグすると移動できます。
- **チャット** から会話を作成します。サイドバーの **配置** またはチャット行のドラッグで、同じ会話をボードにも表示できます。現在はローカルのメッセージ記録とフォークに対応しています。
- **全体を表示** で描画・チャート・チャットをまとめて画面に収めます。

- [プロダクト構想](docs/product-concept.md)
- [実装方針](docs/implementation-plan.md)
- [実装と技術検証の Issue](https://github.com/tomo-x7/mindplane/issues/1)
