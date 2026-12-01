-- Backfill published course topics on first install; a replay preserves later editorial changes.
DO $migration$
DECLARE
    installed boolean := (
        SELECT count(*) = 2 FROM pg_attribute
        WHERE attrelid = 'public.courses'::regclass AND NOT attisdropped
          AND attname IN ('category', 'tags')
    );
BEGIN
    ALTER TABLE public.courses
        ADD COLUMN IF NOT EXISTS category text,
        ADD COLUMN IF NOT EXISTS tags jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(tags) = 'array');
    IF NOT installed THEN
        UPDATE public.courses AS c
        SET category = coalesce(c.category, s.category),
            tags = CASE WHEN c.tags = '[]'::jsonb THEN to_jsonb(s.tags) ELSE c.tags END
        FROM (VALUES
            ('632feea0-a4d2-4152-bc5c-b8f74754f604', 'Web3 与区块链', ARRAY['比特币','以太坊','Solidity']),
            ('2afaa677-1f07-4d36-9b25-129a5fd346f1', 'AI 应用开发', ARRAY['Python','LangChain','LangGraph']),
            ('b2a30001-0001-4001-8001-000000000001', '编程基础', ARRAY['Rust','所有权','智能指针']),
            ('4a7a0001-0001-4001-8001-000000000001', '编程基础', ARRAY['Java','Maven','Spring Boot']),
            ('e97b2fe6-e858-4cc1-a8ee-11467006879b', '交易系统', ARRAY['多链钱包','TRON','Solana','EVM']),
            ('56ae39a4-08b4-4fec-8b86-98281565babf', '交易系统', ARRAY['CEX','现货撮合']),
            ('e46dde59-615e-4135-9adc-63fe6ce63f86', 'Web3 与区块链', ARRAY['TRON','能量租赁'])
        ) AS s(id, category, tags)
        WHERE c.id = s.id::uuid;
    END IF;
END
$migration$;
