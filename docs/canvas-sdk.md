# キャンバスSDKの比較

Mindplane の Web UI は Quickdraw Core 0.3.0 を採用しています。両 SDK の PoC で描画、チャットと Mermaid のカードの座標追従、保存と復元を確認しました。今回のパン・ズーム計測では Quickdraw のフレーム間隔が短く、Excalidraw は矢印の接続やフレーム、図形ライブラリ、書き出しなど、標準の編集機能が豊富です。

Mindplane の描画ツールバーは Web UI が描画します。ツール選択、スタイル、履歴、画像操作は Quickdraw の公開 API を呼び出し、フレーム・資料・チャットの追加も同じバーで扱います。依存関係には npm 公開版の Quickdraw Core を使います。

| 比較項目 | Quickdraw Core 0.3.0 | Excalidraw 0.18.1 |
| --- | --- | --- |
| 基本描画 | フリーハンド、図形、矢印、付箋、画像、消しゴム、Undo/Redo | フリーハンド、図形、矢印、テキスト、画像、消しゴム、Undo/Redo |
| 図形編集 | 矢印を曲げられる。Mindplane のフレームは独自実装 | 図形に追従する矢印、フレーム、図形ライブラリを標準提供 |
| チャット・独自 UI | プレーン JavaScript。カメライベントと座標変換 API で HTML カードを配置 | React コンポーネント。カスタム埋め込み用の `renderEmbeddable` と座標変換 API があり、PoC では HTML カードを配置 |
| Mermaid | Mindplane がソースを保存し、チャートとして再編集 | PoC で同じカード表示を確認。公式の別パッケージで Mermaid を編集可能な図形・矢印に変換できる |
| ペン・タッチ | 筆圧付きの線、ペン使用時のタッチ制御、ピンチズーム | 筆圧付きの自由描画、ペンモード、タッチ操作 |
| 一時描画 | レーザーポインター。リモートの軌跡を表示する API がある | レーザーポインター。ポインター更新イベントとレーザー表示用のデータ型がある |
| 保存・外部連携 | JSON スナップショット、PNG 出力 | `.excalidraw` JSON、PNG・SVG・クリップボード出力、図形ライブラリ |
| 同期を組むための API | 追加・更新・削除の差分通知と `applyDiff` | `onChange` で要素・状態・添付を取得し、`updateScene` や `reconcileElements` で反映 |
| ライセンス・導入 | MIT。Core はランタイム依存なし | MIT。React が必要 |

現在の Mindplane はボード全体をスナップショットとして保存しています。共同編集では、どちらの SDK を使う場合も、操作の認可と競合制御をホスト側が担います。Mermaid のソースを保持するカードと、Mermaid を個別の図形に変換する機能は、それぞれ異なる編集方法を提供します。

## 計測条件

Linux のヘッドレス Chromium 156.0.8078.79、1280 × 800 の同じ表示領域を使用しました。300 個と 3,000 個の同じ配置・寸法の矩形を読み込みました。各 SDK のカメラを毎フレーム更新し、30 フレームの準備運転後にパン・ズームを 100 フレームずつ 3 回計測しました。Quickdraw はカメラ専用の `setCamera`、Excalidraw はシーン更新用の `updateScene({ appState })` を使っています。フレーム間隔は `requestAnimationFrame` の時刻差です。

各列は 3 回の測定値の中央値です。p95 は 100 フレームのうち遅い側の目安です。

| 図形数 | SDK | p50 (ms) | p95 (ms) | 25 ms を超えたフレーム数 |
| --- | --- | ---: | ---: | ---: |
| 300 | Quickdraw | 16.7 | 16.8 | 3 |
| 300 | Excalidraw | 16.8 | 83.3 | 47 |
| 3,000 | Quickdraw | 16.7 | 33.3 | 9 |
| 3,000 | Excalidraw | 66.6 | 199.9 | 99 |

300 図形ではフレーム間隔の中央値はほぼ同じで、遅い側で差が出ました。3,000 図形では中央値と p95 の両方で Quickdraw が短くなりました。数値には組み込み API とカードの再配置の処理も含まれます。手描きとホイール操作は動作確認の対象で、所要時間の比較は上記の API 経由のカメラ操作に限ります。実機でのペン、筆圧、タッチの検証は端末品質の Issue で扱います。[対象端末と性能の Issue #19](https://github.com/tomo-x7/mindplane/issues/19)

Mindplane はチャットカード、Mermaid ソース編集、ホスト側での保存・同期をアプリで持ちます。その構成では、フレーム間隔が短く、描画レコードの差分を扱いやすい Quickdraw が適しています。図形に追従する矢印、既存の図形ライブラリ、SVG 出力を優先する設計なら、Excalidraw の標準機能が実装量を減らせます。

- [比較 PoC と再実行手順](../experiments/canvas-sdk/README.md)
- [Quickdraw Core](https://github.com/quickdrawjs/quickdraw)
- [Excalidraw 0.18.1 の機能](https://github.com/excalidraw/excalidraw/tree/v0.18.1)
- [Excalidraw SDK API](https://docs.excalidraw.com/docs/@excalidraw/excalidraw/api/props/)
- [Mermaid to Excalidraw](https://github.com/excalidraw/mermaid-to-excalidraw)
