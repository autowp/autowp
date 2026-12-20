SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE author_cleanup_outbox (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    objection_id bigint      NOT NULL REFERENCES gdpr_objection (id) ON DELETE CASCADE,
    kind         text        NOT NULL,
    picture_id   bigint,
    CHECK (
        (kind = 'exif' AND picture_id IS NOT NULL)
        OR (kind IN ('copyrights', 'comments') AND picture_id IS NULL)
    )
);

CREATE INDEX author_cleanup_outbox_objection ON author_cleanup_outbox (objection_id);
