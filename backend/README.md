# random_typing_backend

Go / PostgreSQL による本人のアカウント管理と文字別累積統計 API。専用リポジトリの作業コピーがないため、この仕様書リポジトリの `backend/` に独立した Go module として実装している。仕様は [docs/backend.md](../docs/backend.md)、期待結果は [test-design/backend.md](../test-design/backend.md) を参照する。

## 起動

Go 1.27 以降、PostgreSQL 17 以降を使用する。空の専用 DB を作成し、実行ユーザーにそのスキーマのテーブル・索引作成権限を付与する。初回起動時のマイグレーションは単一トランザクションで実行し、再起動時は適用済み版を確認する。既存のゲーム成績は移行しない。

```sh
cd backend
go mod download
export DATABASE_URL='postgres://typing_user:password@127.0.0.1:5432/random_typing?sslmode=require'
export PUBLIC_ORIGIN='https://typing.example'
export TRUSTED_PROXY_CIDRS='127.0.0.1/32,::1/128'
export LISTEN_ADDR='127.0.0.1:8080'
go run ./cmd/api
```

`PUBLIC_ORIGIN` は末尾 `/` を含まない HTTPS オリジン、`TRUSTED_PROXY_CIDRS` は直接接続する Nginx の送信元だけを指定する。任意のクライアントを含む CIDR は設定しない。API の既定待受けは loopback。`DATABASE_URL`・パスワード・Cookie をコマンド履歴や共有ログへ記録しないよう、配備ではシークレット設定から渡す。

Nginx は TLS を終端し、同じオリジンの `/api/v1/` を Go に転送する。以下の転送設定に加え、TLS・静的配信を設定し、末尾の公開条件を確認する。

```nginx
location /api/v1/ {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_set_header X-Forwarded-Proto https;
}
```

Go は実際の接続元が信頼 CIDR 内にあることと、単一の有効な `X-Real-IP` を検査する。ブラウザーの転送元ヘッダーと `X-Forwarded-For` は認証・制限の根拠にしない。更新要求では単一の `Origin` が設定値と完全一致することも要求する。CORS は有効にしない。32 KiB を超える本文は API が `413` を返すため、プロキシ側で先に本文サイズを制限する場合もこの API 契約を保つ必要がある。

認証と本人向けの全応答には `Cache-Control: no-store` を付与する。セッション Cookie は `__Host-random_typing_session; Path=/; Secure; HttpOnly; SameSite=Strict`、固定 7 日、有効期限ちょうどから無効。期限切れ DB 行は起動時と 1 時間ごとに削除する。期限判定は削除処理の実行時期に依存しない。通常リクエストの context は 20 秒で期限切れとし、DB のロック待ちや接続待ちも取り消して `503 unavailable` を返す。SIGINT / SIGTERM では 10 秒間通常完了を待ち、猶予後は処理中リクエストの context を取り消して HTTP 接続を閉じ、DB 接続を解放する。

## パスワード拒否リスト

NFC 正規化後の完全一致で拒否する。`security.go` に、連番・反復した password / qwerty / letmein などと、広く例示される公開済みパスフレーズの初期リストを同梱している。公開前に、運用側で漏えいパスワードを含む追加リストの更新元・更新間隔を定め、次の設定で取り込む。

`PASSWORD_BLOCKLIST_FILE` に UTF-8 ファイルを指定すると、1 行 1 パスワードのリストを追加する。各行は NFC 正規化後 15〜128 コードポイントを要求し、前後の空白を照合に残す。空行・不正な長さ・読み込み失敗は起動失敗にする。ファイル更新後にプロセスを再起動する。追加リストと組込値を併用し、登録・変更時に適用する。

## 検証

```sh
cd backend
go test ./...
go vet ./...
TEST_DATABASE_URL='postgres://typing_test:password@localhost:5432/typing_test?sslmode=disable' \
  go test -tags=integration ./...
```

結合試験は `TEST_DATABASE_URL` がない場合に失敗する。必ずテスト専用 PostgreSQL を指定する。各ケースは乱数名の独立スキーマを作成して実マイグレーションを適用し、終了後にスキーマごと削除する。認証・ハッシュ・DB トランザクションを置き換えず、ログイン競合試験では照合後・ユーザーロック前のチャネル同期点だけを使う。

```sh
mkdir -p coverage
go test -coverpkg=./internal/... -coverprofile=coverage/unit.out ./...
TEST_DATABASE_URL='...' go test -tags=integration -coverpkg=./internal/... \
  -coverprofile=coverage/combined.out ./...
go tool cover -func=coverage/combined.out
```

テスト名の BU-01 / BU-04 / BU-05、BI-01〜05 / BI-08 / BI-10 は設計書の ID に対応する。C0 は上記 Go statement coverage、C1 は別途分岐計測で報告し、C0 の数値で代用しない。`cmd/api` は起動配線なので内部ロジックの集計から除外する。生成した coverage 出力は Git 管理しない。

## 実装境界と公開前の残件

- `internal/domain` は入力不変条件、104 単位の並び、正規化・ダイジェスト・整数比の四捨五入を持つ。`usecase` は認証・乱数・時計・保存先のポートを定義する。HTTP と SQL は指標の計算式を持たない。
- 保存・セッション発行・失効・変更・削除は同じユーザー行をロックし、ロック後にセッションと資格情報を再確認する。受付と全統計は 1 トランザクションで更新し、同じユーザーと UUID の同一内容は再加算しない。取得は認証と両配列を同一スナップショットから読む。
- ログはサーバー生成の要求 ID、経路テンプレート、結果コード、処理時間だけを記録する。本文・入力値・成績・Cookie・ダイジェスト・内部エラー詳細は記録しない。レート制限は単一プロセス内で送信元ごとに 60 秒 10 回、ログイン ID ごとにも 60 秒 10 回。失効した窓は後続要求で破棄する。複数プロセスへの拡張時は共有制限器の設計が必要。
- API は本人の差分のスキーマと原子受理を保証する。ブラウザーがゲームを実施した事実、正常終了、入力計測の真正性までは保証しない。
- 認証の公開前に、フロントエンドの認証 UI、計測・任意保存・主体変更・再認証と BE-01〜07 の Playwright E2E を完成させる。配信側では広告用構成を分離し、認証 API に到達できるオリジンで広告 JS を配信していない履歴を、旧資材・既存タブ・ロールバックも含めて確認する。
- 本番の負荷・バックアップ保持期間・復旧目標・削除済みデータを再公開しない復旧手順・監視閾値は運用受け入れで確定する。
