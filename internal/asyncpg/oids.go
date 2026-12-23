// The OIDs of asyncpg/protocol/pgtypes.pxi, and its BUILTIN_TYPE_OID_MAP.

package asyncpg

const (
	oidBool                     = 16
	oidBytea                    = 17
	oidChar                     = 18
	oidName                     = 19
	oidInt8                     = 20
	oidInt2                     = 21
	oidInt4                     = 23
	oidRegproc                  = 24
	oidText                     = 25
	oidOID                      = 26
	oidTid                      = 27
	oidXid                      = 28
	oidCid                      = 29
	oidPgDdlCommand             = 32
	oidJSON                     = 114
	oidXML                      = 142
	oidPgNodeTree               = 194
	oidSmgr                     = 210
	oidTableAmHandler           = 269
	oidIndexAmHandler           = 325
	oidPoint                    = 600
	oidLseg                     = 601
	oidPath                     = 602
	oidBox                      = 603
	oidPolygon                  = 604
	oidLine                     = 628
	oidCidr                     = 650
	oidFloat4                   = 700
	oidFloat8                   = 701
	oidAbstime                  = 702
	oidReltime                  = 703
	oidTinterval                = 704
	oidUnknown                  = 705
	oidCircle                   = 718
	oidMacaddr8                 = 774
	oidMoney                    = 790
	oidMacaddr                  = 829
	oidInet                     = 869
	oidArrayText                = 1009
	oidArrayOID                 = 1028
	oidAclitem                  = 1033
	oidBpchar                   = 1042
	oidVarchar                  = 1043
	oidDate                     = 1082
	oidTime                     = 1083
	oidTimestamp                = 1114
	oidTimestamptz              = 1184
	oidInterval                 = 1186
	oidTimetz                   = 1266
	oidBit                      = 1560
	oidVarbit                   = 1562
	oidNumeric                  = 1700
	oidRefcursor                = 1790
	oidRegprocedure             = 2202
	oidRegoper                  = 2203
	oidRegoperator              = 2204
	oidRegclass                 = 2205
	oidRegtype                  = 2206
	oidRecord                   = 2249
	oidCstring                  = 2275
	oidAny                      = 2276
	oidAnyarray                 = 2277
	oidVoid                     = 2278
	oidTrigger                  = 2279
	oidLanguageHandler          = 2280
	oidInternal                 = 2281
	oidOpaque                   = 2282
	oidAnyelement               = 2283
	oidAnynonarray              = 2776
	oidUUID                     = 2950
	oidTxidSnapshot             = 2970
	oidFdwHandler               = 3115
	oidPgLsn                    = 3220
	oidTsmHandler               = 3310
	oidPgNdistinct              = 3361
	oidPgDependencies           = 3402
	oidAnyenum                  = 3500
	oidTsvector                 = 3614
	oidTsquery                  = 3615
	oidGtsvector                = 3642
	oidRegconfig                = 3734
	oidRegdictionary            = 3769
	oidJSONB                    = 3802
	oidAnyrange                 = 3831
	oidEventTrigger             = 3838
	oidJSONPath                 = 4072
	oidRegnamespace             = 4089
	oidRegrole                  = 4096
	oidRegcollation             = 4191
	oidAnymultirange            = 4537
	oidAnycompatiblemultirange  = 4538
	oidPgBrinBloomSummary       = 4600
	oidPgBrinMinmaxMultiSummary = 4601
	oidPgMcvList                = 5017
	oidPgSnapshot               = 5038
	oidXid8                     = 5069
	oidAnycompatible            = 5077
	oidAnycompatiblearray       = 5078
	oidAnycompatiblenonarray    = 5079
	oidAnycompatiblerange       = 5080
	oidOid8                     = 6437
	oidRegdatabase              = 6490
)

var builtinTypeNames = map[uint32]string{
	oidAbstime:                  "abstime",
	oidAclitem:                  "aclitem",
	oidAnyarray:                 "anyarray",
	oidAnycompatiblearray:       "anycompatiblearray",
	oidAnycompatiblemultirange:  "anycompatiblemultirange",
	oidAnycompatiblenonarray:    "anycompatiblenonarray",
	oidAnycompatible:            "anycompatible",
	oidAnycompatiblerange:       "anycompatiblerange",
	oidAnyelement:               "anyelement",
	oidAnyenum:                  "anyenum",
	oidAnymultirange:            "anymultirange",
	oidAnynonarray:              "anynonarray",
	oidAny:                      "any",
	oidAnyrange:                 "anyrange",
	oidBit:                      "bit",
	oidBool:                     "bool",
	oidBox:                      "box",
	oidBpchar:                   "bpchar",
	oidBytea:                    "bytea",
	oidChar:                     "char",
	oidCid:                      "cid",
	oidCidr:                     "cidr",
	oidCircle:                   "circle",
	oidCstring:                  "cstring",
	oidDate:                     "date",
	oidEventTrigger:             "event_trigger",
	oidFdwHandler:               "fdw_handler",
	oidFloat4:                   "float4",
	oidFloat8:                   "float8",
	oidGtsvector:                "gtsvector",
	oidIndexAmHandler:           "index_am_handler",
	oidInet:                     "inet",
	oidInt2:                     "int2",
	oidInt4:                     "int4",
	oidInt8:                     "int8",
	oidInternal:                 "internal",
	oidInterval:                 "interval",
	oidJSONB:                    "jsonb",
	oidJSON:                     "json",
	oidJSONPath:                 "jsonpath",
	oidLanguageHandler:          "language_handler",
	oidLine:                     "line",
	oidLseg:                     "lseg",
	oidMacaddr8:                 "macaddr8",
	oidMacaddr:                  "macaddr",
	oidMoney:                    "money",
	oidName:                     "name",
	oidNumeric:                  "numeric",
	oidOid8:                     "oid8",
	oidOID:                      "oid",
	oidOpaque:                   "opaque",
	oidPath:                     "path",
	oidPgBrinBloomSummary:       "pg_brin_bloom_summary",
	oidPgBrinMinmaxMultiSummary: "pg_brin_minmax_multi_summary",
	oidPgDdlCommand:             "pg_ddl_command",
	oidPgDependencies:           "pg_dependencies",
	oidPgLsn:                    "pg_lsn",
	oidPgMcvList:                "pg_mcv_list",
	oidPgNdistinct:              "pg_ndistinct",
	oidPgNodeTree:               "pg_node_tree",
	oidPgSnapshot:               "pg_snapshot",
	oidPoint:                    "point",
	oidPolygon:                  "polygon",
	oidRecord:                   "record",
	oidRefcursor:                "refcursor",
	oidRegclass:                 "regclass",
	oidRegcollation:             "regcollation",
	oidRegconfig:                "regconfig",
	oidRegdatabase:              "regdatabase",
	oidRegdictionary:            "regdictionary",
	oidRegnamespace:             "regnamespace",
	oidRegoperator:              "regoperator",
	oidRegoper:                  "regoper",
	oidRegprocedure:             "regprocedure",
	oidRegproc:                  "regproc",
	oidRegrole:                  "regrole",
	oidRegtype:                  "regtype",
	oidReltime:                  "reltime",
	oidSmgr:                     "smgr",
	oidTableAmHandler:           "table_am_handler",
	oidText:                     "text",
	oidTid:                      "tid",
	oidTime:                     "time",
	oidTimestamp:                "timestamp",
	oidTimestamptz:              "timestamptz",
	oidTimetz:                   "timetz",
	oidTinterval:                "tinterval",
	oidTrigger:                  "trigger",
	oidTsmHandler:               "tsm_handler",
	oidTsquery:                  "tsquery",
	oidTsvector:                 "tsvector",
	oidTxidSnapshot:             "txid_snapshot",
	oidUnknown:                  "unknown",
	oidUUID:                     "uuid",
	oidVarbit:                   "varbit",
	oidVarchar:                  "varchar",
	oidVoid:                     "void",
	oidXid8:                     "xid8",
	oidXid:                      "xid",
	oidXML:                      "xml",
	oidArrayOID:                 "oid[]",
	oidArrayText:                "text[]",
}
