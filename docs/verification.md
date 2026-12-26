# 検証記録

## キャンバス

Linux のヘッドレス Chromium 156.0.8078.79、1280 × 800 のビューポートで PoC を計測しました。描画オブジェクトを配置してパンとズームを繰り返し、100 フレームずつ 3 回測っています。表は各試行のフレーム間隔の p95 です。60 fps の目安は約 16.7 ms です。

| オブジェクト数 | Quickdraw | Excalidraw |
| ---: | ---: | ---: |
| 300 | 16.7〜16.8 ms | 66.7〜100.0 ms |
| 3,000 | 16.8〜33.4 ms | 166.7〜216.7 ms |

Quickdraw の中央値は両方の件数で 16.7 ms でした。3,000 件では一部の試行で p95 が 33.4 ms になりました。[SDK の比較](canvas-sdk.md)

```sh
npm ci
npm run build:canvas
CHROMIUM_PATH=/usr/bin/chromium npm run bench:canvas
```

## アプリケーション

- Linux の Chromium で、描画と保存の競合、スタイラスの筆圧、ペン使用後の指入力、ゲスト参加・失効、チャットのフォークとサーバー側の履歴復元を確認しました。スタイラス入力はブラウザーでエミュレートしました。
- ホストの HTTP を遮断した静的ゲスト UI から、ローカルのシグナリング Worker と TURN/TCP で接続・編集・再接続を確認しました。ゲスト AI は別の Board Server で動かし、ホスト上の保存と権限を確認しました。
- Wrangler のローカルランタイムで Worker と静的ゲスト UI の同一オリジン配信を確認しました。SQLite-backed Durable Object を使用し、ブラウザーからホストへの HTTP を遮断した状態で、WebRTC 編集・再接続・招待の失効を確認しました。公開後の疎通チェックもローカルで実行しました。
- 署名不正の拒否、Web UI・Board Server・アダプターの独立した切り替え、ランチャーによる再起動とロールバック、稼働中の Board Server で次の AI 実行からアダプターを切り替える動作を確認しました。
- Windows amd64 と macOS arm64 向けに Board Server とランチャーをクロスビルドしました。各 OS と iPad Safari での実行、実機のペン入力、外部ネットワーク間の接続は追加検証として管理しています。[検証 Issue](https://github.com/tomo-x7/mindplane/issues/19)
