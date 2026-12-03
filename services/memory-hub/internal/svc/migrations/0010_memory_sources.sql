ALTER TABLE memory_intents ADD COLUMN source_conversation text NOT NULL DEFAULT '';
ALTER TABLE memory_intents ADD COLUMN purge_source text NOT NULL DEFAULT '';
ALTER TABLE memory_facts ADD COLUMN source_conversation text NOT NULL DEFAULT '';
