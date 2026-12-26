# AI共同思考ホワイトボード — 実装方針・未決定事項

2026-12-27時点の実装設計記録。プロダクトの目的・体験は[アイデアまとめ](https://chatgpt.com/space/page_ac60f8017dd88191a34204931d58abed)を参照。本ページは技術方針と未決定事項を管理する。実装は未着手で、性能・認証・ネットワーク動作は未検証。

# 1. 確定した全体方針

- Go製の自己ホスト型Board Serverが本体。Webクライアントは表示・入力・描画・操作を担当する。

- Serverがボードの正本、チャット、AI実行、権限、保存を管理する。従来のAI BridgeはこのServerに統合する。

- Windows/macOS/LinuxをServerの必須対応OSとし、Web UIはPCとiPadOS（タッチ・スタイラス）を重視する。Android/iOSは追加候補。

- Serverなしのブラウザ単独利用は切り捨てる。ホストServerに一時参加するゲストはインストール不要で利用できる。

- ローカルPC、自宅サーバー、個人用VPSで動作できるようにする。個人のAI契約を優先し、中央のアカウント基盤やAI中継サービスを持たない。

- ServerとWeb UIは独立更新できるようにし、同一Originで提供する。公開静的サイトはゲスト参加にも使用する。

```mermaid
flowchart TD
    CF[Cloudflare 静的配信・Signaling] -. 接続確立 .-> H[Host Board Server / Go]
    CF -. 接続確立 .-> G[Guest Board Server / Go]
    CF -. 接続確立 .-> B[Guest Browser]
    P[Owner PC / iPad] <-->|HTTP / WebSocket| H
    W[Guest Web UI] <-->|HTTP / WebSocket| G
    G <-->|WebRTC| H
    B <-->|WebRTC| H
    H --> A[Host AI Runtime]
    G --> X[Guest AI Runtime]
    H --> F[Board File]
```

# 2. キャンバス・操作・軽量化

- SDKはExcalidrawとQuickdrawの2候補を比較する。tldrawはライセンス上の理由から候補外。React等のUIフレームワークはSDK選定後に決定。

- 自由描画、図形、矢印、接続、テキスト、付箋、画像・資料、フレーム、チャット、Mermaidチャートを扱う。チャートはレンダリング表示からダブルクリック等でMermaidソース編集へ移行する。

- ペン・マウス・タッチを扱い、永続描画と指差し・囲み・仮線などの一時描画を分離する。AIの描画も逐次反映する。

- チャットはサイドバーとキャンバスの両方で同一セッションを表示できる。サイドバーからドラッグして配置する。

- 描画入力・パン・ズームはクライアントで即時処理。楽観的更新、画面外オブジェクトの描画省略、チャット表示の遅延展開、Mermaidキャッシュなどを使用し、AI推論中も操作感を維持する。

- [Excalidraw](https://github.com/excalidraw/excalidraw) / [Quickdraw](https://github.com/quickdrawjs/quickdraw) の性能・拡張性・ペン対応は未検証。

# 3. データ・保存

- 図形、線、接続、チャート、チャット、記憶、添付、フレームなどを型付きの統一オブジェクトとして扱う。共通ID・参照・操作インターフェースを持ち、型固有のデータは分離する。表示位置とチャット実体も分離する。

- 共有メモリはボード全体から参照可能。会話履歴は独立させ、他チャットや関連オブジェクトの情報は必要に応じて取得する。Add Contextで範囲を囲み、対象を会話へ追加する。

- 一つのボードを単一ファイルとして持ち運び可能にする。ZIP＋JSON（manifest、objects、views、chats、assets、任意のhistory、thumbnail）が有力候補で形式は未確定。Serverが自動保存し、ブラウザは正本を持たない。

- ボードには会話履歴を保存するが、ネイティブAIセッションの内部状態をそのまま移植できるとは限らない。資格情報、ペアリングトークン、秘密鍵をファイルに含めない。

# 4. AIエージェント・プラグイン

- Codex、Antigravity、Claudeの3プロバイダーを標準搭載する（公式CLI等のインストール・サブスクリプション認証条件は要検証）。CodexはNative app-server、AGYは公式ACP、ClaudeはClaude Code/Agent SDK/ACPが候補。

- 本体をフォーク・再ビルドせず、任意のAIを個人Serverへ追加可能にする。汎用ACP接続を標準搭載し、ネイティブ固有機能に対応する外部Provider Protocolを検討する。外部プラグインをGoのプロセス内に直接ロードせず、子プロセス・stdio JSON-RPC等で接続する方針。

- 共通化は薄くし、セッション、メッセージ、ストリーム、承認、中断を共通化する。Capability Negotiationでモデル・推論強度・Steer・ネイティブフォークなどの固有機能を出し分ける。

- ボード操作はMCPを共通化：オブジェクト検索、取得、作成、更新、削除、関連情報、スクリーンショット、一時描画など。他チャットも共通参照対象。Tool Callを逐次適用する。

- AI設定、追加、認証、モデル設定は原則Web画面。プラグイン登録・起動はOwner限定で、ゲストやAI自身には許可しない。公式認証を利用し、ユーザーごとの契約利用枠は共有しない。

- [ACP](https://agentclientprotocol.com/protocol/v1/overview)、[Codex app-server](https://learn.chatgpt.com/docs/app-server)、[AGY ACP](https://antigravity.google/docs/cli/acp/)。

# 5. チャットと実行セッション

- チャット単位の独立した履歴・所有権・参照情報。単一所有者が操作し、他者はRead Onlyおよびフォーク可能。表示位置・ブラウザ接続と会話の実体は分離する。

- ネイティブセッションは各自のServerが管理。複数ボード・複数端末・複数チャットへの対応。1チャットのメインターンは一つを基本とし、別チャットの並列実行は可能。Steer/Queue/Interruptは対応プロバイダーに応じて動作させる。

- ブラウザを閉じてもServerが起動中ならAI処理は継続可能。再接続時に状態を復元。ゲストが接続を失った場合は古い状態に基づく編集を確定せず、ホスト再接続・最新状態取得が必要。

- 他者チャットのフォークは保存された文脈から自身のAIセッションを新規生成する方式を基本候補とする。他者の認証情報は引き継がない。既存会話の中でプロバイダーを切り替える挙動は未決定。

# 6. 共同編集とゲスト参加

- ホスト権威型・中央正本。CRDTは採用しない方針。ホストServerが順序、競合、権限、確定操作と保存を管理する。ゲストの楽観的更新と確定差分配信を分離する。

- 共同編集はShareから始まる一時的な参加であり、恒久的なリモートボード登録ではない。招待URL/QRで参加し、ホスト終了・退出で共有終了。ホスト側に確定状態が残る。持ち帰り・保存権限は未決定。

- Browserのみのゲストは公開UIからホストServerとP2P接続しAI以外の共同作業に参加する。Join with My AIは自身のServer経由で参加し、自身のAIを利用する。ホスト・ゲストともAI契約は各自管理。ゲストAIのボード操作もホストが検証する。 Join with My AI の会話履歴はホストのボードへ自動共有・保存し、ゲスト退出後も残す。

- カーソル、仮線、描画途中の座標は一時イベント。確定した図形・チャート・会話・共有メモリは正本へ保存。

# 7. P2P・ネットワーク・インフラ

- 共同編集はWebRTC DataChannelを基本とする。ホストを中心とするスター型、ServerとServerまたはBrowserを直接接続。Pion WebRTCがGo実装候補。HTTPポートがlocalhost限定でもWebRTC用通信とシグナリングで参加可能（NAT/FW次第）。

- Cloudflare Workers + SQLite-backed Durable Objects（WebSocket Hibernationを検討）でシグナリング専用サービスを無料枠で運用する方針。静的WebホスティングもCloudflare候補。ルーム作成、参加、Offer/Answer/ICE交換、終了、期限のみを管理し、ボードや会話、AI認証情報は保管しない。

- Google・Cloudflareの公開STUNを変更可能なデフォルトとして利用する方針（利用条件と可用性を確認）。TURNはOptional、ユーザー指定可能とし、必要なネットワークでは中継を使用する。手動URL交換は代替候補だが初期の標準UXにはしない。

- 直接HTTPS接続も代替経路候補。公開VPS、VPN、Cloudflare Tunnel、外部HTTPSリバースプロキシを利用者が選べるようにする。P2P・AI実行・Owner認証を分離する。

- [Pion](https://github.com/pion/webrtc) / [Cloudflare Durable Objects料金](https://developers.cloudflare.com/durable-objects/platform/pricing/) / [WebRTC](https://webrtc.org/getting-started/peer-connections)。

# 8. 認証・認可・公開運用

- 単一Ownerの自己ホスト型。自前のアカウント基盤なし。Owner認証方式は pairing（1回限りのペアリング＋端末セッション）、local（loopbackのみの認証省略）、cloudflare-access（AccessのJWTに認証委任、アプリ独自ログインは不要）。

- localは外部公開・リバースプロキシ不可とし、Host/Origin検証などを維持する。Cloudflare Accessは署名・issuer・audience・期限等を検証し、単にヘッダーを信じない。AccessとTunnelは区別する。Ownerだけが通過できるAccessポリシーを前提とする。

- Guestは期限付きの招待トークンで特定Board/Roomだけに参加。Viewer/Editor等の具体的権限は要確定。Signalingへの参加権とボードへの参加権を分離し、ホストが操作ごとに認可する。Guestにホスト側AIの実行や管理権限を付与しない。

- デフォルトHTTPはloopbackのみ。LAN・Publicは明示的な設定と信頼できるTLSを使用。VPN、Cloudflare Tunnelや外部HTTPSプロキシ経由の一般的な443アクセスをサポートする。LANのローカルCA・自己署名証明書・iPad向け証明書プロファイルQRは対応候補。自己署名の警告無視に依存する正式運用は避ける。

- CSRF、Origin/Host検証、DNS rebinding対策、招待トークンの失効・再利用防止、WebSocketの認証認可、入力・サイズ制限、AIエージェントのサンドボックス、XSS/Markdown/Mermaidの安全なレンダリングを実装・検証する。

- [Cloudflare Access JWT検証](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/authorization-cookie/validating-json/) / [OWASP WebSocket Security](https://cheatsheetseries.owasp.org/cheatsheets/WebSocket_Security_Cheat_Sheet.html)。

# 9. Web管理、配布・更新

- CLIはServer起動/常駐設定、初回ペアリング、緊急復旧に限定。以降の通常操作はWeb UI。プロバイダー追加/設定/認証、ボード管理、モデル選択、端末管理、再ペアリング、招待、STUN/TURN、ログ、実行状態、バックアップ、更新をWebから扱う。プロバイダー側のCLI専用認証は例外となりうる。

- Web UIを静的配信し、Serverがバージョン単位で取得・キャッシュして同一Originで提供する方式を候補とする。Server/Web/Adapterの更新を分離し、署名・整合性・互換性・ロールバックを設計する。

- 音声はOptional。描きながら音声入力し、AIが読み上げ・リアルタイム描画する体験は将来検討。音声なしでもコアが成立する。

# 10. 未決定事項・検証項目

## 最優先（実現性を左右する）

- Excalidraw vs Quickdraw：独自チャットUI、Mermaid、データモデルとの統合、タッチ・筆圧・パームリジェクション、数千オブジェクト時の快適さ、ライセンスと保守性。UIフレームワークはこの後に決定。

- Codex Business/Google AI Pro/Claude：公式認証・契約枠・利用条件、MCP、独自機能、復元/フォーク、並列実行、VPSのヘッドレス認証、Windows/macOS/Linux動作。既存契約での外部連携が全て確定済みという扱いにしない。

- Goの外部プロバイダー用共通プロトコル、ACP設定・Capability UI、標準3プロバイダーのアダプター選択、プラグイン起動・配布・安全性。

## データ・操作

- 正式なオブジェクトスキーマ、SDKストアとServer正本のマッピング、ID/リビジョン、トランザクション、競合時の再試行・Undo。

- ZIP＋JSONの確定、作業中の保存方式、原子的保存、クラッシュ復旧、アセット参照、スキーマ移行、履歴・バックアップ。

- チャットの配置・表示・ズーム、会話所有権とカードの移動権限、同時入力、別AIへの切替/フォーク、再開時の履歴移植。

- 共有メモリの自動/明示更新、Add Contextの範囲選択、Snapshot/Live Reference、一時描画の寿命・参照記録、AIによる編集承認・取り消し、ペンと指の使い分け。

## 共同編集・認証

- 招待UX（Browser vs My AI、ローカルServerへのリンク引き渡し）、ゲストのチャット所有権/退出時の扱い、持ち帰り、接続復旧/ICE Restart、ホスト停止時の動作、同一ボード複数ホスト時の扱い。

- シグナリングプロトコル、ルーム期限、ホスト承認、招待トークンと接続相手の紐づけ、濫用対策、無料枠規模・TURN需要、Pionと各端末の接続実測。

- Ownerの新規端末登録/失効、複数端末識別、Cloudflare Accessの設定と検証、ローカルCAの安全な配布、公開Server・プラグイン・AIツールのセキュリティ検証。

## 運用・品質

- CLIバイナリとWeb UIの配布/更新/署名/ロールバック、認証設定変更や更新での復旧、Serverログ、バックアップ、エラー表示。

- iPad Safari・Windows/macOS/Linuxの実機テスト、描画性能目標（60fpsを暫定検証目安）、チャット数やオブジェクト数による負荷、外部参加者の接続テスト。

- Optional：音声入力・読み上げ・割り込み・描画同期・コスト。
