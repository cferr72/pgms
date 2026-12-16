CREATE EXTENSION citext;
CREATE EXTENSION hstore SCHEMA public;
CREATE SCHEMA app;
CREATE SCHEMA "Mixed Case";
COMMENT ON SCHEMA app IS 'the round trip''s schema';
CREATE TYPE app.mood AS ENUM ('sad', 'ok', 'happy');
CREATE DOMAIN app.posint AS int CHECK (VALUE > 0);
CREATE TYPE app.pair AS (a int, b text);
CREATE TYPE app.floatrange AS RANGE (subtype = float8);
CREATE SEQUENCE app.ticket START 1000 INCREMENT 7;
SELECT setval('app.ticket', 1049, true);
CREATE TABLE app.parent (
	id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name text NOT NULL UNIQUE,
	ci citext,
	code text COLLATE "C",
	mood app.mood DEFAULT 'ok',
	qty app.posint,
	p app.pair,
	price numeric(12, 4),
	big bigint,
	flag bool,
	d date,
	ts timestamptz,
	iv interval,
	raw bytea,
	doc jsonb,
	js json,
	u uuid,
	addr inet,
	ints int[],
	tags text[],
	pt point,
	tv tsvector,
	h hstore,
	r app.floatrange,
	twice int GENERATED ALWAYS AS (qty * 2) STORED,
	ticket int DEFAULT nextval('app.ticket'),
	CHECK (price >= 0)
) WITH (fillfactor = 90);
COMMENT ON TABLE app.parent IS 'every type';
COMMENT ON COLUMN app.parent.doc IS 'a jsonb column';
INSERT INTO app.parent (name, ci, code, mood, qty, p, price, big, flag, d, ts, iv, raw, doc, js, u, addr, ints, tags, pt, tv, h, r)
SELECT 'p' || g, 'Ci' || g, 'c' || g, (ARRAY['sad','ok','happy'])[1 + g % 3]::app.mood, g, ROW(g, 't' || g)::app.pair,
	g * 1.25, g::bigint * 10000000000, g % 2 = 0, date '2026-01-01' + g, timestamptz '2026-01-01 00:00:00+00' + g * interval '1 hour',
	g * interval '1 minute', decode(lpad(to_hex(g), 8, '0'), 'hex'), jsonb_build_object('g', g, 'odd', g % 2 = 1),
	('{"g": ' || g || '}')::json, md5(g::text)::uuid, ('10.0.' || g % 256 || '.1')::inet, ARRAY[g, g + 1],
	ARRAY['a' || g, NULL], point(g, -g), to_tsvector('simple', 'word' || g || ' other'), hstore('k', g::text),
	app.floatrange(g, g + 0.5)
FROM generate_series(1, 500) g;
INSERT INTO app.parent (name, tags, doc) VALUES
	(E'tab\there, new\nline, back\\slash, quote '' and "', ARRAY[E'x\ty', '{brace}', ''], '{"ü": "ß €"}'),
	('unicode ÄÖÜ 日本語 🐘', NULL, NULL);
CREATE TABLE app.child (
	id bigserial PRIMARY KEY,
	parent_id int NOT NULL REFERENCES app.parent ON DELETE CASCADE,
	during tstzrange,
	note text,
	EXCLUDE USING gist (during WITH &&)
);
INSERT INTO app.child (parent_id, during, note)
SELECT g, tstzrange(timestamptz '2026-01-01 00:00+00' + g * interval '1 day', timestamptz '2026-01-01 00:00+00' + (g + 1) * interval '1 day'),
	CASE WHEN g % 5 = 0 THEN NULL ELSE repeat('n', g % 50) END
FROM generate_series(1, 500) g;
CREATE INDEX child_note ON app.child (lower(note)) WHERE note IS NOT NULL;
CREATE INDEX parent_doc ON app.parent USING gin (doc);
CREATE INDEX parent_multi ON app.parent (mood, d DESC NULLS LAST);
CREATE STATISTICS app.parent_stats (dependencies) ON qty, price FROM app.parent;
CREATE TABLE app.events (id int, at date NOT NULL, payload text) PARTITION BY RANGE (at);
CREATE TABLE app.events_2026 PARTITION OF app.events FOR VALUES FROM ('2026-01-01') TO ('2027-01-01');
CREATE TABLE app.events_other PARTITION OF app.events DEFAULT;
INSERT INTO app.events SELECT g, date '2025-12-01' + g, 'e' || g FROM generate_series(1, 400) g;
CREATE UNLOGGED TABLE app.scratch (k text PRIMARY KEY, v int);
INSERT INTO app.scratch VALUES ('a', 1), ('b', 2);
CREATE TABLE "Mixed Case"."Odd Table" ("Id" int PRIMARY KEY, "Value Col" text);
INSERT INTO "Mixed Case"."Odd Table" SELECT g, 'v' || g FROM generate_series(1, 20) g;
CREATE VIEW app.v AS SELECT p.name, c.note FROM app.parent p JOIN app.child c ON c.parent_id = p.id;
CREATE MATERIALIZED VIEW app.mv AS SELECT mood, count(*) AS n FROM app.parent GROUP BY mood;
CREATE UNIQUE INDEX mv_mood ON app.mv (mood);
CREATE FUNCTION app.add(a int, b int) RETURNS int LANGUAGE sql IMMUTABLE AS 'SELECT a + b';
CREATE FUNCTION app.touch() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	NEW.note := coalesce(NEW.note, '') || '!';
	RETURN NEW;
END $$;
CREATE TRIGGER child_touch BEFORE UPDATE ON app.child FOR EACH ROW EXECUTE FUNCTION app.touch();
CREATE PROCEDURE app.bump(n int) LANGUAGE plpgsql AS $$ BEGIN PERFORM setval('app.ticket', nextval('app.ticket') + n); END $$;
CREATE AGGREGATE app.total(int) (SFUNC = app.add, STYPE = int, INITCOND = '0');
COMMENT ON FUNCTION app.add(int, int) IS 'adds';
CREATE RULE scratch_keep AS ON DELETE TO app.scratch WHERE OLD.k = 'a' DO INSTEAD NOTHING;
ALTER TABLE app.parent ENABLE ROW LEVEL SECURITY;
CREATE POLICY parent_visible ON app.parent FOR SELECT TO PUBLIC USING (flag IS NOT FALSE);
GRANT USAGE ON SCHEMA app TO PUBLIC;
GRANT SELECT ON app.v TO PUBLIC;
REVOKE EXECUTE ON FUNCTION app.add(int, int) FROM PUBLIC;
ALTER DEFAULT PRIVILEGES IN SCHEMA app GRANT SELECT ON TABLES TO PUBLIC;
CREATE FUNCTION app.on_ddl() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN END $$;
CREATE EVENT TRIGGER pgms_rt_ddl ON ddl_command_end EXECUTE FUNCTION app.on_ddl();
CREATE PUBLICATION pgms_rt_pub FOR TABLE app.parent, app.child;
SELECT lo_from_bytea(0, convert_to(repeat('large object ', 1000), 'UTF8'));
SELECT lo_from_bytea(0, '\x00ff00ff'::bytea);
