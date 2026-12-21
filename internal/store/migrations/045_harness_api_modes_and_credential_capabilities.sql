ALTER TABLE harnesses
  ADD COLUMN IF NOT EXISTS supported_api_modes JSONB NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN IF NOT EXISTS preferred_api_mode TEXT NOT NULL DEFAULT '';

UPDATE harnesses
SET supported_api_modes = '["responses"]'::jsonb,
    preferred_api_mode  = 'responses'
WHERE id = 'codex';

UPDATE harnesses
SET supported_api_modes = '["responses", "chat_completions"]'::jsonb,
    preferred_api_mode  = 'responses'
WHERE id = 'opencode';

UPDATE harnesses
SET supported_api_modes = '["chat_completions"]'::jsonb,
    preferred_api_mode  = 'chat_completions'
WHERE id = 'hermes';

ALTER TABLE service_credentials
  ADD COLUMN IF NOT EXISTS discovered_capabilities JSONB;
