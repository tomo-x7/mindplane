# キャンバスSDK比較 PoC

同じボード形状と HTML カードを Quickdraw Core と Excalidraw に配置します。ペンで描画し、チャットカードに文字を入力して保存すると、ブラウザの再読み込み後も復元できます。チャットと Mermaid のカードは、各 SDK のカメラ座標から位置とズームを計算します。

ルートで実行します。

```sh
pnpm install --frozen-lockfile
pnpm run dev:canvas
```

画面上部で SDK と図形数を選びます。保存先はこの PoC のブラウザ内ストレージです。

## 自動比較

```sh
pnpm --filter @mindplane/canvas-sdk-poc exec playwright install chromium
pnpm run build:canvas
pnpm run bench:canvas
```

既存の Chromium を使う場合は `CHROMIUM_PATH` に実行ファイルのパスを指定してください。ベンチマークはペン描画、ホイール操作、パン・ズーム時のカードの位置、チャット入力と描画の再読み込みを検証してから、フレーム間隔を JSON で出力します。

[比較結果と採用理由](../../docs/canvas-sdk.md)
