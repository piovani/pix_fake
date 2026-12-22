-- the retention periods count from the end of the relationship; accounts closed before this count from today
ALTER TABLE accounts ADD COLUMN closed_at timestamptz;
UPDATE accounts SET closed_at = now() WHERE status = 'CLOSED';

-- empties the personal fields of a stored document at any depth and keeps its shape, so that it still reads
CREATE FUNCTION redact_personal(v jsonb) RETURNS jsonb LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE jsonb_typeof(v)
        WHEN 'object' THEN COALESCE((SELECT jsonb_object_agg(k, CASE
            WHEN lower(k) = 'infoadicionais' AND jsonb_typeof(x) = 'array' THEN '[]'::jsonb
            WHEN lower(k) = ANY (ARRAY['name','nome','taxid','tax_id','cpf','cnpj','key','chave','email','logradouro','cidade','uf','cep',
                'branch','account','account_number','message','description','contract','contrato','solicitacaopagador',
                'creditorname','creditortaxid','debtorname','debtortaxid','payertaxid','payerbranch','payeraccount','payercity',
                'receivertaxid','receiverbranch','receiveraccount']) AND jsonb_typeof(x) = 'string' THEN '""'::jsonb
            ELSE redact_personal(x) END)
            FROM jsonb_each(v) AS e(k, x)), '{}'::jsonb)
        WHEN 'array' THEN COALESCE((SELECT jsonb_agg(redact_personal(x) ORDER BY n) FROM jsonb_array_elements(v) WITH ORDINALITY AS e(x, n)), '[]'::jsonb)
        ELSE v END
$$;
