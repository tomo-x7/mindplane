# キャンバスSDKの比較

Mindplane の Web UI は Quickdraw Core 0.3.0 を採用します。Excalidraw 0.18.1 との比較では、両方で描画、カードの座標追従、保存と復元が動作しました。Quickdraw は React を追加せずに組み込め、レコード単位の変更通知を現在のボードモデルに接続できます。

| 比較項目 | Quickdraw Core 0.3.0 | Excalidraw 0.18.1 |
| --- | --- | --- |
| ライセンス | MIT | MIT |
| 組み込み | プレーン JavaScript | React コンポーネント |
| データ連携 | Store のスナップショットと差分通知 | シーン全体の取得、初期データ、変更イベント |
| チャットと Mermaid | SDK の座標変換で HTML カードを配置 | シーンのスクロール量とズームから HTML カード位置を計算 |

## 計測条件

Linux のヘッドレス Chromium 156.0.8078.79、1280 × 800 の同じ表示領域を使用しました。300 個と 3,000 個の同じ配置・寸法の矩形を読み込みました。各 SDK の公開カメラ API を使い、30 フレームの準備運転後にパン・ズームを 100 フレームずつ 3 回計測しました。フレーム間隔は `requestAnimationFrame` の時刻差です。

各列は 3 回の測定値の中央値です。p95 は 100 フレームのうち遅い側の目安です。

| 図形数 | SDK | p50 (ms) | p95 (ms) | 25 ms を超えたフレーム数 |
| --- | --- | ---: | ---: | ---: |
| 300 | Quickdraw | 16.7 | 16.8 | 3 |
| 300 | Excalidraw | 16.8 | 83.3 | 47 |
| 3,000 | Quickdraw | 16.7 | 33.3 | 9 |
| 3,000 | Excalidraw | 66.6 | 199.9 | 99 |

この PoC では、3,000 個の矩形を読み込んだ場合も Quickdraw のフレーム間隔が短く、カードの座標追従と保存・復元の要件も満たしました。数値は公開カメラ API を連続で呼ぶ、この実装と計測環境での結果です。実機でのペン、筆圧、タッチの検証は端末品質の Issue で扱います。[対象端末と性能の Issue #19](https://github.com/tomo-x7/mindplane/issues/19)

- [比較 PoC と再実行手順](../experiments/canvas-sdk/README.md)
- [Quickdraw Core](https://github.com/quickdrawjs/quickdraw)
- [Excalidraw API](https://docs.excalidraw.com/docs/@excalidraw/excalidraw/api/props/)
