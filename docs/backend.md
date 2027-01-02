# バックエンド設計

## 1. 対象と構成

`random_typing_backend` は Go と PostgreSQL で、ログイン ID・パスワードによる本人のアカウント管理、アルファベット・平仮名の累積統計、直近10回までの練習結果を提供する。公開環境では Nginx が `/play.html`、`/login.html`、`/mypage.html` の静的配信と `/api/v1/` の Go API への転送を同じオリジンで行う。

フロントエンドは出題・キー判定・計時・ゲーム全体の結果計算を担当する。ログイン済みで開始したゲームでは、終了時に文字別の件数と時間の合計、今回の成績を確定する。保存資格を満たすときは、結果画面に移った時点から本人を確認し、その差分と集計値を API に自動送信する。フロントエンドが正常終了と保存資格を判定し、Go は本人認証・開始時の主体照合・保存内容のスキーマ検証と原子的な保存を保証して、正確率と速度を算出する。API は出題列や入力履歴を受け取らず、実際のプレイ完了・入力の真正性を立証するものではない。ゲストも同じゲームをプレイできる。

| 要件 | 対応する設計 |
| --- | --- |
| [FR-11](requirements.md#4-機能要件) | §2 ID・パスワードによるアカウント管理 |
| [FR-12](requirements.md#4-機能要件) | §3.1 アルファベット 26 字の正確率・速度 |
| [FR-13](requirements.md#4-機能要件) | §3.2 平仮名 104 出題単位の正確率・速度 |
| [FR-14](requirements.md#4-機能要件) | §3〜5 本人の自動保存・閲覧・再送時の整合性 |
| [FR-15](requirements.md#4-機能要件) | §2・§4 の本人向け API を[マイページ](mypage.md)から利用 |
| [NFR-05〜07](requirements.md#5-非機能要件) | §3.3 プレイ中の独立性、§2・§7 通信とデータの扱い |

## 2. アカウントと認証

- ログイン ID は ASCII の英数字・`_`・`-` の 3〜50 字。英大文字を小文字化して一意に保存し、空白を含む値は拒否する。パスワードは NFC 正規化後 8〜128 Unicode コードポイント。前後の空白も照合対象とする。登録・変更ではよく使われるパスワードの拒否リストに完全一致する値を拒否する。メールアドレス・氏名・電話番号の入力欄や保存項目は設けない。 このサービスの最小長はプレイ後の要望に基づく。参照元の NIST SP 800-63B-4 では、単要素のパスワードに 15 文字以上を求めている。 [NIST のパスワード指針](https://pages.nist.gov/800-63-4/sp800-63b.html#password-verifiers)
- パスワードは個別のランダムなソルト付き Argon2id でハッシュ化する。初期パラメータはメモリー 19 MiB、反復 2、並列度 1。アルゴリズム・パラメータ・ソルト・ハッシュを自己記述する形式で保存する。ログイン失敗は ID 未登録とパスワード不一致のどちらも同じ `401 invalid_credentials` とし、未登録時にも同等のハッシュ処理を行う。 [OWASP Password Storage Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html)
- 登録とログインは別操作。ログイン成功時に暗号学的乱数 32 バイトのセッショントークンを発行し、DB には SHA-256 のダイジェストと有効期限を保存する。Cookie は `__Host-random_typing_session; Path=/; Secure; HttpOnly; SameSite=Strict` とし、`Domain` は省略する。新規セッションの期限は発行から 1 時間で、Cookie は `Max-Age=3600` と同じ期限の `Expires` を送る。利用中も期限は延長しない。発行済みのセッションを含め、サーバーは `expires_at` と `created_at + 1 時間` の早い方に達した時点で失効と判定する。期限切れの Cookie が残っていても、認証が必要な API は `401 unauthorized` を返す。ログイン成功時に提示された旧セッションは失効させる。ログアウトはその端末のセッションを失効させ、Cookie を消す。 [OWASP Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
- パスワード変更とアカウント削除には現在のパスワードが必要。変更成功時は全セッションを失効させ、以後は新しいパスワードでログインする。削除成功時は全セッション、文字別統計、練習結果、保存受付記録を DB から同時に削除する。パスワードを忘れた場合の復旧とログイン ID の変更は初版の対象外。
- 更新系 API は `Origin` が設定済みの公開オリジンと完全一致するときだけ受け付ける。欠落・`null`・他オリジンは `403` とし、CORS を有効にしない。登録・ログイン・パスワード変更・アカウント削除には送信元単位、ログインには正規化済み ID 単位でもレート制限を適用する。初期値は各キーで 60 秒間に 10 リクエストまでとし、超過時は `429` と `Retry-After` を返す。初版の単一 Go プロセスでは制限用のキーをメモリーに保持し、窓の終了後に破棄する。送信元は信頼する Nginx が上書きした値から取得する。 [OWASP CSRF Prevention Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html)

## 3. 文字別統計

ゲームの正誤・プレイ期限は既存の[ゲーム仕様](game-rules.md)と[ローマ字入力仕様](romanization.md)に従う。フロントエンドはプレイ開始を 0 とする単調時計を使い、各時刻を開始からの整数ミリ秒へ切り捨ててから差を取る。期限前かどうかは丸める前の時刻で判定する。同じミリ秒の複数入力は処理順を保持する。KPS と正確率はゲーム結果画面の既存の計算に従う。

### 3.1 アルファベット別

小文字に正規化した、**実際に押した英字** `a`〜`z` ごとに集計する。たとえば `a` 待ちで `x` を押すと、`x` の試行が 1 増える。アポストロフィーはゲーム全体・平仮名の計測では従来どおり回答キーとして扱う。

| 保存する値 | 定義 |
| --- | --- |
| `totalCount` | その英字を押した回答イベント数。正解・ミスの両方を含む |
| `correctCount` | そのうち正解として受理された数 |
| `correctDurationMs` | 正解したときだけ、直前の回答イベントから当該イベントまでの時間を足す。直前のイベントはミスやアポストロフィーも含み、問題をまたいで引き継ぐ。ゲーム最初の回答ではプレイ開始から計る |

**正確率**は `correctCount / totalCount × 100`。**速度**は `1000 × correctCount / correctDurationMs` キー/秒。例として、`a` 待ちで `x@100ms → A@250ms` と入力した場合、`x` は 0%、`a` は 100%・6.7 キー/秒となる。

### 3.2 平仮名別

「あ」「きゃ」「っ」など、[出題集合](game-rules.md#2-出題)の 104 単位ごとに集計する。正確率は、その単位を**一度もミスせず完了した割合**とする。

1. 問題完了時は、受理したローマ字列に一致する完了経路を使う。時間切れで問題の途中なら、受理済み入力を接頭辞に持つ経路のうち、終了時点のガイドと同じ優先順位の経路を使う。複数の完了経路がある場合も、完了経路の中でガイドと同じ優先順位を適用する。
2. 選んだ経路を出題単位ごとのローマ字に区切る。時系列のそれぞれの回答について、その時点で受理済みのキー数を 0 始まりの位置とし、その位置のローマ字を所有する出題単位に割り当てる。ミスでは受理済みのキー数を進めない。促音の子音重ねでは先頭の子音が「っ」、残りが直後の単位に属する。
3. 1 回以上の回答が割り当たった出題位置を試行とする。必要なキーをすべて受理した位置を完了、かつミスが 0 件ならミスなし完了とする。時間切れで回答済みだが未完了の位置は試行にだけ含める。完全に未入力の位置や次問の予備は集計しない。
4. 完了した単位では、開始から最後に受理されたキーまでを所要時間とする。単位の開始は、問題の先頭ならその問題を現在の問題に切り替えた時刻、それ以外なら直前の単位の最後に受理されたキーの時刻。ミスと修正にかかった時間も含む。時間切れで未完了の位置の時間は足さない。

| 保存する値 | 定義 |
| --- | --- |
| `attemptCount` | 回答があった出題位置の数 |
| `completedCount` | 完了した位置の数 |
| `cleanCount` | ミスなしで完了した位置の数 |
| `completedDurationMs` | 完了した位置の所要時間の合計 |

**正確率**は `cleanCount / attemptCount × 100`。**速度**は `1000 × completedCount / completedDurationMs` 出題単位/秒。

| 入力例（問題提示は 0ms） | 集計結果 |
| --- | --- |
| 「んか」の先頭で `n@100 → q@140 → k@200 → a@300` | `n / ka`。`q` は「か」のミス。「ん」は (試行1, 完了1, ミスなし1, 100ms)、「か」は (1, 1, 0, 200ms) |
| 同じ出題で `n@100 → q@140 → n@180 → k@220 → a@300` | `nn / ka`。`q` は「ん」のミス。「ん」は (1, 1, 0, 180ms)、「か」は (1, 1, 1, 120ms) |
| 同じ出題で `n@100` の後に時間切れ | ガイド優先の `nn / ka`。「ん」は (1, 0, 0, 0ms)、「か」は試行なし |
| 「っか」の先頭で `k@100 → k@200 → a@300` | `k / ka`。「っ」は (1, 1, 1, 100ms)、「か」は (1, 1, 1, 200ms) |

### 3.3 保存タイミングと表示

- プレイ開始時のログイン状態と内部ユーザー ID を保持する。時間切れで完了したゲームに限り、回答から得た差分にゲームごとの UUID v4 を付けて確定する。無入力・ゲスト・中止・準備失敗では自動保存しない。判定対象外のキーは差分に含めない。
- ブラウザーは問題ごとの集計に必要な回答だけをメモリーに保持し、問題完了・時間切れ・中止時に原データを破棄する。送信対象は文字別の件数・合計時間、今回の成績の集計値、制限時間、保存用識別子。出題列・個々のキー入力・キー順序・イベント時刻は送信しない。プレイ中の通信に依存せず、結果画面は保存の完了前に表示する。
- 保存資格はフロントエンドが確定する。英字の `totalCount` 合計（正解とミス。アポストロフィーは除く）と平仮名の `attemptCount` 合計（回答を割り当てた出題位置。同じ位置での複数キーやミスは 1 試行）のそれぞれが 10,000 以下なら保存できる。一方でも 10,001 以上なら、正常終了のゲーム全体の成績は通常どおり表示し、「文字別の保存上限を超えたため、今回の成績は保存できません」と案内して差分を送信しない。上限超過が確定したら文字別の差分・原データを破棄してよいが、全体の計数・計時・出題・結果・再挑戦を止めない。API も同じ上限を防衛的に検証する。
- 保存資格のある結果は、結果画面への初回遷移で保存処理を 1 回だけ開始する。本人確認後に開始時の `userId` と一致したときに限り、確定した UUID・差分・集計値を `PUT /api/v1/me/typing-results/{resultId}` に送る。確認・送信中もゲーム全体の成績を表示する。再描画・フォーカス復帰・重複した終了通知で保存処理を再起動せず、同じ結果の送信中は二重送信を抑える。保存応答を確認できなかった場合は再送できる状態にし、集計値も含め同じ保存内容を送る。
- 再送可能な保存失敗では結果画面の「再送」から、同じ UUID と確定差分を送る。`401` の期限切れでは「再ログインして保存」を表示し、結果画面内の再認証モーダルを開く。結果画面・開始時の内部ユーザー ID・UUID・差分はメモリーに保持し、ログイン成功の `userId` が開始時の ID と一致したときだけモーダルを閉じて「再送」を有効にする。再認証後の送信は利用者の再送操作で行う。別アカウントで成功した場合は未保存分を破棄し、そのアカウントには送らず、破棄を案内する。
- 再認証の失敗・通信障害ではモーダル内で再試行でき、結果と未保存分を保持する。キャンセル・Escape ではモーダルを閉じて結果へ戻り、未保存分を保持して再認証をやり直せる。明示的ログアウト、別アカウントの検出、結果画面からの離脱（再挑戦・設定変更を含む）、ページ再読み込みでは未保存分を破棄する。未保存・保存失敗・送信中にアプリ内で離脱するときは「保存されていない成績は失われます」と確認し、取り消せば保持する。再読み込み・ページを閉じる操作ではブラウザー標準の離脱警告を要求するが、ブラウザーが表示しない場合も復元しない。既にサーバーで受理された保存は離脱で取り消さない。保存後は「保存済み」と表示する。
- 別タブの認証変更の検出と遅延応答の無効化は[画面仕様 §7](screens.md#7-アカウントと統計)に従う。期限切れや再確認中は同じ結果の再認証に備えて未保存分を保持するが、主体が違うと判明した時点で破棄する。プレイ中に別主体への変更や明示的ログアウトを検出したゲームは、全体の練習を続けても文字別保存の資格を失い、後で元の主体に戻っても復活させない。
- 累積値から計算する。ゲームごとの率・速度は平均しない。取得対象は §4 に従い、速度の時間分母が 0 なら `null` とし、画面では `—` を表示する。正確率と速度はサーバーで整数比から小数第 1 位へ四捨五入し、JSON の文字列として返す。件数と累積時間も整数の十進文字列で返す。

## 4. API 契約

基底パスは `/api/v1`。JSON のフィールド名は camelCase。JSON 本文のあるリクエストは `application/json` を要求し、未知・重複フィールドや余分な JSON 値は拒否する。本人向け応答と認証応答は `Cache-Control: no-store` とする。

| メソッド・パス | 入力 | 成功時 |
| --- | --- | --- |
| `POST /users` | `loginId`, `password` | `201`。`userId`（十進文字列）、`loginId` |
| `POST /sessions` | `loginId`, `password` | `200`。Cookie を設定し、`userId`, `loginId` を返す |
| `DELETE /sessions/current` | Cookie | `204`。セッションが失効済み・未設定の場合も Cookie を消す |
| `GET /me` | Cookie | `200`。`userId`, `loginId` |
| `PUT /me/password` | Cookie、`currentPassword`, `newPassword` | `204`。全セッションの失効と Cookie の削除 |
| `POST /me/deletion` | Cookie、`currentPassword` | `204`。アカウントの削除と Cookie の削除 |
| `PUT /me/typing-results/{resultId}` | Cookie、結果の UUID v4、下記の差分と集計値 | 初回・同一内容の再送とも `204` |
| `GET /me/typing-results` | Cookie | `200`。`userId`（十進文字列）と下記の `results`。未記録なら `results: []` |
| `GET /me/typing-stats` | Cookie、任意の並べ替え・件数クエリ | `200`。`userId` と `alphabet`、`hiragana` の累積配列。未記録の表は `[]` |

保存リクエスト例（60 秒ゲームで、問題の冒頭の「か」に `k@100ms → a@300ms` と入力して終了した場合）。

```json
{
  "playUserId": "42",
  "durationSeconds": 60,
  "summary": { "correctKeys": 2, "missKeys": 0, "completedQuestions": 0 },
  "alphabet": [
    { "letter": "a", "totalCount": 1, "correctCount": 1, "correctDurationMs": 200 },
    { "letter": "k", "totalCount": 1, "correctCount": 1, "correctDurationMs": 100 }
  ],
  "hiragana": [
    { "unit": "か", "attemptCount": 1, "completedCount": 1, "cleanCount": 1, "completedDurationMs": 300 }
  ]
}
```

- 保存リクエストは 32 KiB まで。`durationSeconds` は 60 / 120 / 240。各配列は必須で、一方が空でもよい。両方空は拒否する。英字 26 字・平仮名 104 単位から各値を最大 1 行、各行の試行は 1 以上とする。英字の全試行と平仮名の全試行は、配列ごとに 10,000 以下。すべての件数・時間が非負整数で、`correctCount <= totalCount`、`cleanCount <= completedCount <= attemptCount`。完了数が 0 の時間は 0、英字の正解数が 0 の時間は 0。時間の合計は配列ごとに設定秒数 × 1,000ms 以下。平仮名の全試行数と全完了数の差は最大 1。アルファベット行の時間と平仮名行の時間は別指標のため、両配列を合算して上限判定しない。
- `playUserId` はプレイ開始時のアカウントとの照合にだけ使う。DB の所有者は認証セッションから決め、一致しなければ `409 account_changed`。ブラウザーが測定した値は本人の練習用統計として扱う。正常終了・無入力等の保存資格はクライアントの責務であり、API は認証主体、上記スキーマ、受付の重複判定と原子性を検証する。スキーマに適合する本人の差分から、ゲームの実施や正しい計測の事実までは検証しない。
- 履歴に対応するクライアントは `summary` に[ゲーム全体の成績](game-rules.md#6-成績)の `correctKeys`、`missKeys`、`completedQuestions` を必ず含める。いずれも非負の整数とし、`correctKeys + missKeys` は 1〜9,007,199,254,740,991 とする。`correctKeys` は英字の `correctCount` の合計以上、`missKeys` は英字の `totalCount - correctCount` の合計以上、`completedQuestions` は `floor(correctKeys / 20)` 以下とする。結果画面のキー数はアポストロフィーも含み得るため、英字差分から算出しない。`summary` を省略した旧クライアントの保存は従来どおり受理する。`null` や必須項目の欠落は `400 invalid_input` とする。
- 互換性のため、クエリなしでは従来どおり各表の試行数上位10行を選び、英字順・出題順で返す。クエリがある場合は本人の全累積行を表ごとに並べ替えた後、`limit` を各表に適用する。応答項目は同じ。
- 共通の `sort` は `character`（既定）、`accuracy`、`speed`、`attempts`。共通の `order` は `asc`（既定）または `desc`。`alphabet_sort`・`alphabet_order`、`hiragana_sort`・`hiragana_order` はそれぞれの表で共通値を上書きする。`limit` は1〜104の十進整数（既定104）。未定義キー、同じキーの複数指定、空値、不正な値は `400 invalid_input` を返す。
- 文字順は英字 `a`〜`z` と既定の[出題順](romanization.md#1-対応する平仮名と表記)。数値は応答に表示する値で正確に比較し、同値は方向によらず文字の昇順。速度の `null` は昇順・降順とも末尾。例えば `?alphabet_sort=accuracy&alphabet_order=asc&limit=5` は英字の正確率が低い5行と平仮名の先頭5行を返す。
- エラー本文は `{"code":"invalid_input"}` の形。入力不正・現在のパスワード不一致は `400`（後者は `invalid_current_password`）、未認証・期限切れは `401 unauthorized`、許可外オリジンは `403 invalid_origin`、使用中の ID は `409 login_id_taken`、同じ UUID の別内容は `409 result_conflict`、累積値の上限超過は `409 stats_limit_reached`。本文上限超過は `413 body_too_large`、非対応の Content-Type は `415 unsupported_media_type`、回数制限は `429 rate_limited`。一時的な DB 障害は `503 unavailable`、想定外の内部エラーは `500 internal_error` とし、内部情報は返さない。

### 練習結果の取得

`GET /me/typing-results` は Cookie の認証主体に属する結果を `savedAt` の降順、同時刻なら `resultId` の降順で最大10件返す。`savedAt` は最初の受理時にサーバーが設定し、返却時は UTC の RFC 3339 形式とする。`resultId` は保存時の UUID v4。制限時間と件数は JSON 整数、正確率と KPS は[ゲーム仕様](game-rules.md#6-成績)の計算式で小数第1位に丸め、末尾の `0` を保持した十進文字列で返す。応答はエラー時を含め `Cache-Control: no-store` とする。

```json
{
  "userId": "42",
  "results": [
    {
      "resultId": "12345678-1234-4234-8234-123456789abc",
      "savedAt": "2026-12-17T15:04:05Z",
      "durationSeconds": 60,
      "correctKeys": 240,
      "missKeys": 10,
      "accuracyPercent": "96.0",
      "kps": "4.0",
      "completedQuestions": 3
    }
  ]
}
```

## 5. データモデルと整合性

```mermaid
erDiagram
    users ||..o{ auth_sessions : has
    users ||--o{ user_letter_stats : has
    users ||--o{ user_hiragana_stats : has
    users ||--o{ typing_result_receipts : has
    typing_result_receipts ||--o| typing_result_summaries : has

    users {
        bigint id PK
        varchar(50) login_id UK
        text password_hash
        timestamptz created_at
        timestamptz updated_at
    }
    auth_sessions {
        bytea token_digest PK
        bigint user_id FK
        timestamptz created_at
        timestamptz expires_at
    }
    user_letter_stats {
        bigint user_id PK,FK
        varchar(1) letter PK
        bigint total_count
        bigint correct_count
        bigint correct_duration_ms
        timestamptz created_at
        timestamptz updated_at
    }
    user_hiragana_stats {
        bigint user_id PK,FK
        varchar(2) unit PK
        bigint attempt_count
        bigint completed_count
        bigint clean_count
        bigint completed_duration_ms
        timestamptz created_at
        timestamptz updated_at
    }
    typing_result_receipts {
        bigint user_id PK,FK
        uuid result_id PK
        bytea payload_digest
        timestamptz created_at
    }
    typing_result_summaries {
        bigint user_id PK,FK
        uuid result_id PK,FK
        timestamptz saved_at
        integer duration_seconds
        bigint correct_keys
        bigint miss_keys
        bigint completed_questions
    }
```

- `users.id` は自動採番、全列 `NOT NULL`。すべての `user_id` 外部キーは `ON DELETE CASCADE`。セッションは `user_id` と `expires_at` をそれぞれ索引化し、認証と同じ期限条件で期限切れ行を定期削除する。日時は `timestamptz` で保存する。統計行は文字集合、非負整数、分子と分母の関係、試行が正数、正解・完了が 0 の場合の時間 0 を DB 制約でも守る。ダイジェストはそれぞれ 32 バイト。
- 保存前に送信内容を検証し、英字・平仮名の各配列を識別子で整列して、フィールド順を固定した JSON へ再シリアライズする。`summary` のない旧形式の SHA-256 は従来のスキーマ版 `v1` と同一の入力から計算する。`summary` を含む形式は `v2` として集計値も含めて計算する。JSON の空白・項目順・配列の行順が異なる同一内容を同じ受付として判定する。受付記録はアカウントの存続中保持する。
- 保存は単一トランザクションで実施する。ユーザー行をロックしてセッションと `playUserId` を再確認し、`(user_id, result_id)` の受付があればダイジェストを照合する。一致は加算せず `204`、不一致は `409`。未受付なら受付記録を挿入し、全対象行のカウンターと時間を `INSERT ... ON CONFLICT ... DO UPDATE` で加算する。途中失敗・オーバーフロー時は全体をロールバックする。応答を失っても同じ UUID で再送できる。統計取得は英字・平仮名を同一スナップショットから読む。 [PostgreSQL の INSERT](https://www.postgresql.org/docs/current/sql-insert.html)
- 未受付で `summary` がある場合は、同じトランザクションで練習結果を保存し、その本人の最新10件を超えた分を削除する。取得と削除は同じ `saved_at DESC, result_id DESC` を使い、`(user_id, saved_at DESC, result_id DESC)` を索引化する。`saved_at` にはユーザー行のロック取得後に決めた初回の受理時刻を使う。練習結果の追加と削除、受付記録、累積値を一括で確定する。古い練習結果を削除しても受付記録と累積値は保持するため、再送で過去の行が復活することや重複加算はない。アカウント削除では、受付への複合外部キー `ON DELETE CASCADE` によって練習結果も削除される。
- マイグレーションで練習結果のテーブルを追加する。既存の受付には各回の集計値がないため移行対象はスキーマのみとし、累積値と受付記録は引き継ぐ。公開順は DB マイグレーション、新旧の保存形式を受け付ける API、履歴対応クライアントとする。ロールバック時は履歴テーブルを保持し、既に開いた履歴対応タブからの保存・再送を受理できる API を維持する。
- ログイン発行、ログアウト、パスワード変更、削除、統計保存は、同一ユーザーを更新する前に同じユーザー行をロックする。ログイン時は照合に使ったパスワードハッシュが現行のものか確認し、セッションが必要な更新はロック取得後に有効性を確認する。これにより、変更や削除が先に確定した後に、古い資格情報でセッション発行・集計更新が行われることを防ぐ。

## 6. Go の依存方向

```text
cmd/api                        依存の組み立て、サーバー起動・終了
internal/adapter/httpapi        HTTP・JSON・Cookie・エラー変換
internal/adapter/postgres       SQL・トランザクション・マイグレーション接続
internal/adapter/security       Argon2id・トークン発行・レート制限
internal/usecase               登録、セッション管理、パスワード変更、削除、保存、閲覧
internal/domain                ID と統計差分の不変条件、正確率・速度の計算
```

`adapter → usecase → domain` の方向で依存し、`cmd/api` が具象アダプターを組み立てる。DB 操作、パスワードハッシュ、乱数、時計のインターフェースは利用する側で定義する。保存用ポートは「受理済み照合と差分加算を原子的に行う」という契約を持ち、`*sql.Tx` や SQL は PostgreSQL アダプターの内側に置く。HTTP ハンドラーと SQL は集計式を持たない。ゲームのローマ字判定は既存の TypeScript を使い、集計の帰属規則は §3 を基準とする。

## 7. 配信・運用と関連変更

- **フロントエンド**では、既存の自動保存に今回の成績を含め、[マイページ](mypage.md)で練習結果を取得・表示する。プレイ中の入力判定・タイマーはブラウザーで動き続ける。API 障害時もゲストとして開始・再挑戦できる導線を持たせる。
- **インフラ**では PostgreSQL、Go プロセス、HTTPS の同一オリジン転送、DB マイグレーション、期限切れセッションの削除、DB バックアップ・復元を用意する。Nginx はブラウザーが送った転送元ヘッダーを信用せず上書きする。運用ログはリクエスト ID・経路テンプレート・結果コード・処理時間を基本とし、パスワード、Cookie、ダイジェスト、入力や成績の本文を記録しない。アカウント削除前のバックアップから復旧するときは、削除済みデータの再公開を防ぐ復旧手順を用意する。
- **初回導入の公開条件**として、認証・統計を提供する配信構成では、有効な広告 ID が設定されていても広告 JS・初期化・枠を無効にする。同じオリジンの認証 API に到達できる別経路や旧広告有効ビルドにも適用し、広告を動かす旧資材は配信しない。API のない既存の広告用静的配信は維持できる。同一オリジンで広告 JS を配信していない構成・履歴を確認できることを公開条件とし、開いたままの旧広告タブ、旧資材、ロールバックも含めて確認できなければ認証・統計の公開を保留する。別オリジンへの分離は別途決定し、既存の公開 URL をここで変更しない。詳しくは[広告との接続](architecture.md#広告との接続)に従う。空の DB にテーブルを作り、既存のその場限りのプレイ結果は移行しない。公開前に、想定負荷、バックアップの保持期間・復旧目標、復旧手順、サービス監視の閾値を決める。アカウント機能の受け入れは[バックエンドのテスト設計](../test-design/backend.md)に従う。
