SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE comment_submission (
    user_id bigint NOT NULL,
    request_id uuid NOT NULL,
    payload_hash bytea NOT NULL,
    result_id bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, request_id)
);

CREATE INDEX comment_submission_created ON comment_submission (created_at);
