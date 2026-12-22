SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

LOCK TABLE picture_moder_vote_template IN SHARE ROW EXCLUSIVE MODE;

UPDATE picture_moder_vote_template
SET reason = regexp_replace(reason, '^[[:space:]]+|[[:space:]]+$', '', 'g');

DELETE FROM picture_moder_vote_template
WHERE id NOT IN (
  SELECT min(id)
  FROM picture_moder_vote_template
  GROUP BY user_id, vote, reason
);

-- squawk-ignore require-concurrent-index-creation
CREATE UNIQUE INDEX picture_moder_vote_template_unique
ON picture_moder_vote_template (user_id, vote, reason);
