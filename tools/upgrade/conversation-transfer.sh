#!/bin/sh
set -eu

project=${HHUB_PROJECT:?set the installation project}
prefix="$project-"
if [ "$project" = hhub ]; then prefix=; fi
channel="$prefix"channel-hub
postgres="$prefix"postgres
if [ "$(docker inspect -f '{{.State.Running}}' "$channel")" != false ]; then
    echo 'Stop channel-hub before transferring conversation bindings.' >&2
    exit 1
fi

bindings=$(mktemp)
trap 'rm -f "$bindings"' EXIT
docker exec "$postgres" psql -Xq -v ON_ERROR_STOP=1 -U postgres -d channel_hub -c "
COPY (
    SELECT 'mock', external_id, '', conversation_id FROM mock_threads
    UNION ALL SELECT 'telegram', chat_id, topic, conversation_id FROM tg_threads
) TO STDOUT WITH CSV" >"$bindings"

{
    cat <<'SQL'
BEGIN;
LOCK TABLE channel_conversations IN SHARE ROW EXCLUSIVE MODE;
CREATE TEMP TABLE incoming_conversations (
    channel text, peer text, topic text, conversation text,
    PRIMARY KEY (channel,peer,topic)
);
COPY incoming_conversations FROM STDIN WITH CSV;
SQL
    cat "$bindings"
    cat <<'SQL'
\.
INSERT INTO channel_conversations(channel,peer,topic,conversation)
SELECT channel,peer,topic,conversation FROM incoming_conversations src
WHERE NOT EXISTS (
    SELECT 1 FROM channel_conversations dst
    WHERE (dst.channel,dst.peer,dst.topic) = (src.channel,src.peer,src.topic)
);
DO $$
BEGIN
    IF EXISTS (
        SELECT channel,peer,topic,conversation FROM incoming_conversations
        EXCEPT SELECT channel,peer,topic,conversation FROM channel_conversations
    ) THEN
        RAISE EXCEPTION 'conversation transfer would overwrite an existing binding';
    END IF;
END
$$;
SELECT count(*) AS preserved_conversations FROM incoming_conversations;
COMMIT;
SQL
} | docker exec -i "$postgres" psql -Xq -v ON_ERROR_STOP=1 -U postgres -d task_engine -f -
