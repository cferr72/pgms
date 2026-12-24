package query

import "github.com/jackc/pgx/v5/pgtype"

// builtinTypes is pgx's names of the built-in types.
var builtinTypes = pgtype.NewMap()

// moreBuiltinTypes are pg_type's names of the built-in types pgx's map leaves
// out. A built-in type's OID is fixed for good; the list is the same on pg15 to
// pg18 (checked against each).
var moreBuiltinTypes = map[uint32]string{
	22:   "int2vector",
	24:   "regproc",
	30:   "oidvector",
	32:   "pg_ddl_command",
	194:  "pg_node_tree",
	210:  "_pg_type",
	269:  "table_am_handler",
	270:  "_pg_attribute",
	272:  "_pg_proc",
	273:  "_pg_class",
	325:  "index_am_handler",
	775:  "_macaddr8",
	790:  "money",
	791:  "_money",
	1006: "_int2vector",
	1008: "_regproc",
	1013: "_oidvector",
	1263: "_cstring",
	1266: "timetz",
	1270: "_timetz",
	1790: "refcursor",
	2201: "_refcursor",
	2202: "regprocedure",
	2203: "regoper",
	2204: "regoperator",
	2205: "regclass",
	2206: "regtype",
	2207: "_regprocedure",
	2208: "_regoper",
	2209: "_regoperator",
	2210: "_regclass",
	2211: "_regtype",
	2275: "cstring",
	2276: "any",
	2277: "anyarray",
	2278: "void",
	2279: "trigger",
	2280: "language_handler",
	2281: "internal",
	2283: "anyelement",
	2776: "anynonarray",
	2949: "_txid_snapshot",
	2970: "txid_snapshot",
	3115: "fdw_handler",
	3220: "pg_lsn",
	3221: "_pg_lsn",
	3310: "tsm_handler",
	3361: "pg_ndistinct",
	3402: "pg_dependencies",
	3500: "anyenum",
	3615: "tsquery",
	3642: "gtsvector",
	3644: "_gtsvector",
	3645: "_tsquery",
	3734: "regconfig",
	3735: "_regconfig",
	3769: "regdictionary",
	3770: "_regdictionary",
	3831: "anyrange",
	3838: "event_trigger",
	4089: "regnamespace",
	4090: "_regnamespace",
	4096: "regrole",
	4097: "_regrole",
	4191: "regcollation",
	4192: "_regcollation",
	4537: "anymultirange",
	4538: "anycompatiblemultirange",
	4600: "pg_brin_bloom_summary",
	4601: "pg_brin_minmax_multi_summary",
	5017: "pg_mcv_list",
	5038: "pg_snapshot",
	5039: "_pg_snapshot",
	5077: "anycompatible",
	5078: "anycompatiblearray",
	5079: "anycompatiblenonarray",
	5080: "anycompatiblerange",
	6150: "_int4multirange",
	6151: "_nummultirange",
	6152: "_tsmultirange",
	6153: "_tstzmultirange",
	6155: "_datemultirange",
	6157: "_int8multirange",
}

// BuiltinTypeName is the name of the built-in type oid as pg_type spells it
// (int4, timetz, _text), "" for a type a user or an extension created.
func BuiltinTypeName(oid uint32) string {
	if t, ok := builtinTypes.TypeForOID(oid); ok {
		return t.Name
	}
	return moreBuiltinTypes[oid]
}
