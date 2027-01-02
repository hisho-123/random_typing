# Random Typing 仕様管理

寿司打を参考にした、タイピング練習用 Web アプリ「Random Typing」の仕様を管理するリポジトリです。
意味のある単語や文章を問題として選ぶのではなく、ランダムに組み合わせた平仮名を出題します。

## 仕様書

| 文書 | 内容 |
| --- | --- |
| [要件定義](docs/requirements.md) | アプリの目的、対象範囲、要件と採用方針 |
| [ゲーム仕様](docs/game-rules.md) | 出題、制限時間、状態遷移、成績の計算 |
| [ローマ字入力仕様](docs/romanization.md) | 対応する文字、入力表記、正誤判定 |
| [画面仕様](docs/screens.md) | 設定・プレイ・結果画面の表示と操作 |
| [使い方ガイド仕様](docs/guide.md) | 練習前の案内、操作、推奨環境、配信 |
| [使い方ガイドのテスト設計](test-design/guide.md) | ガイドの閲覧・練習への導線・配信の検証 |
| [マイページ仕様](docs/mypage.md) | 本人の直近10回の練習結果、文字別累積成績、アカウント管理、結果画面からの導線 |
| [HTML 画面モック](docs/mockup/index.html) | 設定・カウントダウン・プレイ・結果・[使い方](docs/mockup/index.html#guide)・[マイページ](docs/mockup/index.html#mypage)のデザインと画面遷移 |
| [構成・データ設計](docs/architecture.md) | 実装の責務、データ、関連リポジトリとの関係 |
| [バックエンド設計](docs/backend.md) | Go の責務、アカウント・文字別統計・練習結果の API、ER 図 |
| [受け入れ基準](docs/acceptance-criteria.md) | 実装完了を判断する確認項目 |
| [フロントエンドのテスト設計](test-design/frontend.md) | 要件・受け入れ基準と単体・結合・Playwright E2E の対応、測定条件 |
| [バックエンドのテスト設計](test-design/backend.md) | 認証、統計、保存、マイページの領域横断ケースと測定条件 |

最初に要件定義を読み、実装時にはゲーム仕様・ローマ字入力仕様・画面仕様を参照してください。
検証には受け入れ基準を使用します。

## リポジトリの関係

サービスの識別子は、現在のリポジトリ名に合わせて `random_typing` とします。
共通命名ルールに従う場合の構成は次のとおりです。

| リポジトリ | 役割 | 現状 |
| --- | --- | --- |
| `random_typing_docs` | 仕様・設計の参照元 | 現在は本リポジトリ `random_typing` が担当 |
| [`random_typing_frontend`](https://github.com/hisho-123/random_typing_frontend) | ブラウザーで動作するアプリ | TypeScript・React・pnpm による実装。実行方法と検証記録は実装側の README を参照 |
| [`random_typing_backend`](https://github.com/hisho-123/random_typing_backend) | API・サーバー処理 | [認証構成](docs/architecture.md#本番デプロイ)で Go・PostgreSQL によるアカウントと文字別統計を管理する。起動と検証の手順は実装側の README を参照 |
| `random_typing_infrastructure` | 配信環境・環境管理 | さくら VPS の Nginx で配信。構成は [構成・データ設計](docs/architecture.md) を参照 |

仕様リポジトリの改名は行っていません。`random_typing_frontend` の README から本仕様とテスト設計書を参照します。
公開中のプレイ画面は [typing.hisho-123.com/play.html](https://typing.hisho-123.com/play.html) です。

## 仕様の更新

1. 変更する要件と、影響する入力・画面・成績計算を確認する。
2. 関連する仕様と受け入れ基準を同じ変更で更新する。
3. 関連リポジトリの実装を確認し、必要な実装変更と未対応事項を記録する。

設定値や判定ルールなどの詳細は担当する仕様書で定義し、ほかの文書からは参照します。
受け入れ基準には、検証に必要な入力例と期待値を記載します。

未決定事項と採用方針は[要件定義](docs/requirements.md)で管理します。
