UPDATE agents
SET owner_kind = 'platform',
    updated_at = NOW()
WHERE owner_kind = 'user'
  AND owner_namespace = '';
