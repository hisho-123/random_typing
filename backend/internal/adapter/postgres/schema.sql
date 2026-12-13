CREATE TABLE users (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 login_id varchar(50) NOT NULL UNIQUE CHECK (login_id ~ '^[a-z0-9_-]{3,50}$'),
 password_hash text NOT NULL,
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL
);
CREATE TABLE auth_sessions (
 token_digest bytea PRIMARY KEY CHECK (octet_length(token_digest)=32),
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 created_at timestamptz NOT NULL,
 expires_at timestamptz NOT NULL CHECK (expires_at > created_at)
);
CREATE INDEX auth_sessions_user_id_idx ON auth_sessions(user_id);
CREATE INDEX auth_sessions_expires_at_idx ON auth_sessions(expires_at);
CREATE TABLE user_letter_stats (
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 letter varchar(1) NOT NULL CHECK (letter ~ '^[a-z]$'),
 total_count bigint NOT NULL CHECK (total_count > 0),
 correct_count bigint NOT NULL CHECK (correct_count >= 0 AND correct_count <= total_count),
 correct_duration_ms bigint NOT NULL CHECK (correct_duration_ms >= 0 AND (correct_count > 0 OR correct_duration_ms=0)),
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 PRIMARY KEY(user_id,letter)
);
CREATE TABLE user_hiragana_stats (
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 unit varchar(2) NOT NULL CHECK (unit = ANY(ARRAY['あ','い','う','え','お','か','き','く','け','こ','さ','し','す','せ','そ','た','ち','つ','て','と','な','に','ぬ','ね','の','は','ひ','ふ','へ','ほ','ま','み','む','め','も','や','ゆ','よ','ら','り','る','れ','ろ','わ','を','が','ぎ','ぐ','げ','ご','ざ','じ','ず','ぜ','ぞ','だ','づ','で','ど','ば','び','ぶ','べ','ぼ','ぱ','ぴ','ぷ','ぺ','ぽ','ん','きゃ','きゅ','きょ','しゃ','しゅ','しょ','ちゃ','ちゅ','ちょ','にゃ','にゅ','にょ','ひゃ','ひゅ','ひょ','みゃ','みゅ','みょ','りゃ','りゅ','りょ','ぎゃ','ぎゅ','ぎょ','じゃ','じゅ','じょ','びゃ','びゅ','びょ','ぴゃ','ぴゅ','ぴょ','っ'])),
 attempt_count bigint NOT NULL CHECK (attempt_count > 0),
 completed_count bigint NOT NULL CHECK (completed_count >= 0 AND completed_count <= attempt_count),
 clean_count bigint NOT NULL CHECK (clean_count >= 0 AND clean_count <= completed_count),
 completed_duration_ms bigint NOT NULL CHECK (completed_duration_ms >= 0 AND (completed_count > 0 OR completed_duration_ms=0)),
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 PRIMARY KEY(user_id,unit)
);
CREATE TABLE typing_result_receipts (
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 result_id uuid NOT NULL CHECK (result_id::text ~ '^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'),
 payload_digest bytea NOT NULL CHECK (octet_length(payload_digest)=32),
 created_at timestamptz NOT NULL,
 PRIMARY KEY(user_id,result_id)
);
