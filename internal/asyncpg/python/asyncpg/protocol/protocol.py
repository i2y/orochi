# Copyright (C) 2016-present the asyncpg authors and contributors
# <see AUTHORS file>
#
# This module is part of asyncpg and is released under
# the Apache 2.0 License: http://www.apache.org/licenses/LICENSE-2.0
#
# This file is not in asyncpg 0.32.0, whose module asyncpg.protocol.protocol is
# compiled from Cython. It was made for orochi from encodings.pyx, settings.pyx,
# codecs/base.pyx, prepared_stmt.pyx, scram.pyx, coreproto.pyx, protocol.pyx and
# pgtypes.pxi of asyncpg/protocol, with these changes: it is Python; what runs
# for each message, row and value is in the module _protocol, which is in Go, as
# are the fields of CoreProtocol, whose names begin with an underscore here.

import asyncio
import base64
import builtins
import codecs
import collections
import collections.abc
import hashlib
import hmac
import re
import secrets
import socket
import stringprep
import time
import unicodedata
import weakref

from asyncpg.exceptions import _base as apg_exc_base
from asyncpg import compat
from asyncpg import types as apg_types
from asyncpg import exceptions as apg_exc

from asyncpg.pgproto.pgproto import WriteBuffer
from asyncpg.protocol import _protocol
from asyncpg.protocol._protocol import (
    BUILTIN_TYPE_OID_MAP,
    Codec,
    CoreProtocol,
    _copy_codec,
    _create_record,
    _get_core_codec,
    _get_extra_codec,
    _new_composite_codec,
    _new_derived_codec,
    _new_python_codec,
)
from asyncpg.protocol.record import Record, RecordDescriptor

exceptions = apg_exc


# consts.pxi, pgtypes.pxi

_COPY_BUFFER_SIZE = 524288
_COPY_SIGNATURE = b"PGCOPY\n\377\r\n\0"

MAXBUILTINOID = 9999
TEXTOID = 25

ARRAY_TYPES = {1009, 1028}

BUILTIN_TYPE_NAME_MAP = {v: k for k, v in BUILTIN_TYPE_OID_MAP.items()}

BUILTIN_TYPE_NAME_MAP['smallint'] = \
    BUILTIN_TYPE_NAME_MAP['int2']

BUILTIN_TYPE_NAME_MAP['int'] = \
    BUILTIN_TYPE_NAME_MAP['int4']

BUILTIN_TYPE_NAME_MAP['integer'] = \
    BUILTIN_TYPE_NAME_MAP['int4']

BUILTIN_TYPE_NAME_MAP['bigint'] = \
    BUILTIN_TYPE_NAME_MAP['int8']

BUILTIN_TYPE_NAME_MAP['decimal'] = \
    BUILTIN_TYPE_NAME_MAP['numeric']

BUILTIN_TYPE_NAME_MAP['real'] = \
    BUILTIN_TYPE_NAME_MAP['float4']

BUILTIN_TYPE_NAME_MAP['double precision'] = \
    BUILTIN_TYPE_NAME_MAP['float8']

BUILTIN_TYPE_NAME_MAP['timestamp with timezone'] = \
    BUILTIN_TYPE_NAME_MAP['timestamptz']

BUILTIN_TYPE_NAME_MAP['timestamp without timezone'] = \
    BUILTIN_TYPE_NAME_MAP['timestamp']

BUILTIN_TYPE_NAME_MAP['time with timezone'] = \
    BUILTIN_TYPE_NAME_MAP['timetz']

BUILTIN_TYPE_NAME_MAP['time without timezone'] = \
    BUILTIN_TYPE_NAME_MAP['time']

BUILTIN_TYPE_NAME_MAP['char'] = \
    BUILTIN_TYPE_NAME_MAP['bpchar']

BUILTIN_TYPE_NAME_MAP['character'] = \
    BUILTIN_TYPE_NAME_MAP['bpchar']

BUILTIN_TYPE_NAME_MAP['character varying'] = \
    BUILTIN_TYPE_NAME_MAP['varchar']

BUILTIN_TYPE_NAME_MAP['bit varying'] = \
    BUILTIN_TYPE_NAME_MAP['varbit']

# encodings.pyx

'''Map PostgreSQL encoding names to Python encoding names

https://www.postgresql.org/docs/current/static/multibyte.html#CHARSET-TABLE
'''

ENCODINGS_MAP = {
    'abc': 'cp1258',
    'alt': 'cp866',
    'euc_cn': 'euccn',
    'euc_jp': 'eucjp',
    'euc_kr': 'euckr',
    'koi8r': 'koi8_r',
    'koi8u': 'koi8_u',
    'shift_jis_2004': 'euc_jis_2004',
    'sjis': 'shift_jis',
    'sql_ascii': 'ascii',
    'vscii': 'cp1258',
    'tcvn': 'cp1258',
    'tcvn5712': 'cp1258',
    'unicode': 'utf_8',
    'win': 'cp1521',
    'win1250': 'cp1250',
    'win1251': 'cp1251',
    'win1252': 'cp1252',
    'win1253': 'cp1253',
    'win1254': 'cp1254',
    'win1255': 'cp1255',
    'win1256': 'cp1256',
    'win1257': 'cp1257',
    'win1258': 'cp1258',
    'win866': 'cp866',
    'win874': 'cp874',
    'win932': 'cp932',
    'win936': 'cp936',
    'win949': 'cp949',
    'win950': 'cp950',
    'windows1250': 'cp1250',
    'windows1251': 'cp1251',
    'windows1252': 'cp1252',
    'windows1253': 'cp1253',
    'windows1254': 'cp1254',
    'windows1255': 'cp1255',
    'windows1256': 'cp1256',
    'windows1257': 'cp1257',
    'windows1258': 'cp1258',
    'windows866': 'cp866',
    'windows874': 'cp874',
    'windows932': 'cp932',
    'windows936': 'cp936',
    'windows949': 'cp949',
    'windows950': 'cp950',
}


def get_python_encoding(pg_encoding):
    return ENCODINGS_MAP.get(pg_encoding.lower(), pg_encoding.lower())

# settings.pyx

PG_FORMAT_ANY = -1
PG_FORMAT_TEXT = 0
PG_FORMAT_BINARY = 1

PG_XFORMAT_OBJECT = 1
PG_XFORMAT_TUPLE = 2


class ConnectionSettings(_protocol.ConnectionSettings):
    __slots__ = ()

    def __init__(self, conn_key):
        self._set_text_codec(codecs.lookup('utf-8'), 'utf-8')
        self._data_codecs = DataCodecConfig()

    def add_setting(self, name, val):
        self._settings[name] = val
        if name == 'client_encoding':
            py_enc = get_python_encoding(val)
            codec = codecs.lookup(py_enc)
            self._set_text_codec(codec, codec.name)

    def register_data_types(self, types):
        self._data_codecs.add_types(types)

    def add_python_codec(self, typeoid, typename, typeschema,
                         typeinfos, typekind, encoder, decoder,
                         format):
        if format == 'binary':
            _format = PG_FORMAT_BINARY
            xformat = PG_XFORMAT_OBJECT
        elif format == 'text':
            _format = PG_FORMAT_TEXT
            xformat = PG_XFORMAT_OBJECT
        elif format == 'tuple':
            _format = PG_FORMAT_ANY
            xformat = PG_XFORMAT_TUPLE
        else:
            raise exceptions.InterfaceError(
                'invalid `format` argument, expected {}, got {!r}'.format(
                    "'text', 'binary' or 'tuple'", format
                ))

        self._data_codecs.add_python_codec(typeoid, typename, typeschema,
                                           typekind, typeinfos,
                                           encoder, decoder,
                                           _format, xformat)

    def remove_python_codec(self, typeoid, typename, typeschema):
        self._data_codecs.remove_python_codec(typeoid, typename, typeschema)

    def clear_type_cache(self):
        self._data_codecs.clear_type_cache()

    def set_builtin_type_codec(self, typeoid, typename, typeschema,
                               typekind, alias_to, format):
        if format is None:
            _format = PG_FORMAT_ANY
        elif format == 'binary':
            _format = PG_FORMAT_BINARY
        elif format == 'text':
            _format = PG_FORMAT_TEXT
        else:
            raise exceptions.InterfaceError(
                'invalid `format` argument, expected {}, got {!r}'.format(
                    "'text' or 'binary'", format
                ))

        self._data_codecs.set_builtin_type_codec(typeoid, typename, typeschema,
                                                 typekind, alias_to, _format)

    def __getattr__(self, name):
        if not name.startswith('_'):
            try:
                return self._settings[name]
            except KeyError:
                raise AttributeError(name) from None

        raise AttributeError(
            "'asyncpg.protocol.protocol.ConnectionSettings' object "
            f"has no attribute {name!r}")

    def __repr__(self):
        return '<ConnectionSettings {!r}>'.format(self._settings)


# codecs/base.pyx

def pylong_as_oid(val):
    if not isinstance(val, int):
        raise TypeError('an integer is required')
    if not 0 <= val <= 0xFFFFFFFF:
        raise OverflowError('OID value too large: {!r}'.format(val))
    return int(val)


class DataCodecConfig(_protocol.DataCodecConfig):
    __slots__ = ()

    def add_types(self, types):
        for ti in types:
            oid = ti['oid']

            if self.get_codec(oid, PG_FORMAT_ANY) is not None:
                continue

            name = ti['name']
            schema = ti['ns']
            array_element_oid = ti['elemtype']
            range_subtype_oid = ti['range_subtype']
            if ti['attrtypoids']:
                comp_type_attrs = tuple(ti['attrtypoids'])
            else:
                comp_type_attrs = None
            base_type = ti['basetype']

            if array_element_oid:
                # Array type (note, there is no separate 'kind' for arrays)

                # Canonicalize type name to "elemtype[]"
                if name.startswith('_'):
                    name = name[1:]
                name = '{}[]'.format(name)

                elem_codec = self.get_codec(array_element_oid, PG_FORMAT_ANY)
                if elem_codec is None:
                    elem_codec = self.declare_fallback_codec(
                        array_element_oid, ti['elemtype_name'], schema)

                elem_delim = ti['elemdelim'][0]
                if isinstance(elem_delim, int):
                    elem_delim = chr(elem_delim)

                self._derived_type_codecs[oid, elem_codec.format] = \
                    _new_derived_codec(
                        'array', oid, name, schema, elem_codec, elem_delim)

            elif ti['kind'] == b'c':
                # Composite type

                if not comp_type_attrs:
                    raise exceptions.InternalClientError(
                        f'type record missing field types for composite {oid}')

                comp_elem_codecs = []
                has_text_elements = False

                for typoid in comp_type_attrs:
                    elem_codec = self.get_codec(typoid, PG_FORMAT_ANY)
                    if elem_codec is None:
                        raise exceptions.InternalClientError(
                            f'no codec for composite attribute type {typoid}')
                    if elem_codec.format == PG_FORMAT_TEXT:
                        has_text_elements = True
                    comp_elem_codecs.append(elem_codec)

                element_names = collections.OrderedDict()
                for i, attrname in enumerate(ti['attrnames']):
                    element_names[attrname] = i

                # If at least one element is text-encoded, we must
                # encode the whole composite as text.
                if has_text_elements:
                    elem_format = PG_FORMAT_TEXT
                else:
                    elem_format = PG_FORMAT_BINARY

                self._derived_type_codecs[oid, elem_format] = \
                    _new_composite_codec(
                        oid, name, schema, elem_format, comp_elem_codecs,
                        comp_type_attrs, element_names)

            elif ti['kind'] == b'd':
                # Domain type

                if not base_type:
                    raise exceptions.InternalClientError(
                        f'type record missing base type for domain {oid}')

                elem_codec = self.get_codec(base_type, PG_FORMAT_ANY)
                if elem_codec is None:
                    elem_codec = self.declare_fallback_codec(
                        base_type, ti['basetype_name'], schema)

                self._derived_type_codecs[oid, elem_codec.format] = elem_codec

            elif ti['kind'] == b'r':
                # Range type

                if not range_subtype_oid:
                    raise exceptions.InternalClientError(
                        f'type record missing base type for range {oid}')

                elem_codec = self.get_codec(range_subtype_oid, PG_FORMAT_ANY)
                if elem_codec is None:
                    elem_codec = self.declare_fallback_codec(
                        range_subtype_oid, ti['range_subtype_name'], schema)

                self._derived_type_codecs[oid, elem_codec.format] = \
                    _new_derived_codec(
                        'range', oid, name, schema, elem_codec, None)

            elif ti['kind'] == b'm':
                # Multirange type

                if not range_subtype_oid:
                    raise exceptions.InternalClientError(
                        f'type record missing base type for multirange {oid}')

                elem_codec = self.get_codec(range_subtype_oid, PG_FORMAT_ANY)
                if elem_codec is None:
                    elem_codec = self.declare_fallback_codec(
                        range_subtype_oid, ti['range_subtype_name'], schema)

                self._derived_type_codecs[oid, elem_codec.format] = \
                    _new_derived_codec(
                        'multirange', oid, name, schema, elem_codec, None)

            elif ti['kind'] == b'e':
                # Enum types are essentially text
                self._set_builtin_type_codec(oid, name, schema, 'scalar',
                                             TEXTOID, PG_FORMAT_ANY)
            else:
                self.declare_fallback_codec(oid, name, schema)

    def add_python_codec(self, typeoid, typename, typeschema, typekind,
                         typeinfos, encoder, decoder, format, xformat):
        core_codec = None
        base_codec = None
        oid = pylong_as_oid(typeoid)
        codec_set = False

        # Clear all previous overrides (this also clears type cache).
        self.remove_python_codec(typeoid, typename, typeschema)

        if typeinfos:
            self.add_types(typeinfos)

        if format == PG_FORMAT_ANY:
            formats = (PG_FORMAT_TEXT, PG_FORMAT_BINARY)
        else:
            formats = (format,)

        for fmt in formats:
            if xformat == PG_XFORMAT_TUPLE:
                if typekind == "scalar":
                    core_codec = _get_core_codec(oid, fmt, xformat)
                    if core_codec is None:
                        continue
                elif typekind == "composite":
                    base_codec = self.get_codec(oid, fmt)
                    if base_codec is None:
                        continue

            self._custom_type_codecs[typeoid, fmt] = \
                _new_python_codec(oid, typename, typeschema, typekind,
                                  encoder, decoder, core_codec,
                                  base_codec, fmt, xformat)
            codec_set = True

        if not codec_set:
            raise exceptions.InterfaceError(
                "{} type does not support the 'tuple' exchange format".format(
                    typename))

    def remove_python_codec(self, typeoid, typename, typeschema):
        for fmt in (PG_FORMAT_BINARY, PG_FORMAT_TEXT):
            self._custom_type_codecs.pop((typeoid, fmt), None)
        self.clear_type_cache()

    def _set_builtin_type_codec(self, typeoid, typename, typeschema, typekind,
                                alias_to, format=PG_FORMAT_ANY):
        oid = pylong_as_oid(typeoid)
        codec_set = False

        if format == PG_FORMAT_ANY:
            formats = (PG_FORMAT_BINARY, PG_FORMAT_TEXT)
        else:
            formats = (format,)

        if isinstance(alias_to, int):
            alias_oid = pylong_as_oid(alias_to)
        else:
            alias_oid = BUILTIN_TYPE_NAME_MAP.get(alias_to, 0)

        for format in formats:
            if alias_oid != 0:
                target_codec = self.get_codec(alias_oid, format)
            else:
                target_codec = _get_extra_codec(alias_to, format)

            if target_codec is None:
                continue

            self._custom_type_codecs[typeoid, format] = _copy_codec(
                target_codec, oid, typename, typeschema, typekind)
            codec_set = True

        if not codec_set:
            if format == PG_FORMAT_BINARY:
                codec_str = 'binary'
            elif format == PG_FORMAT_TEXT:
                codec_str = 'text'
            else:
                codec_str = 'text or binary'

            raise exceptions.InterfaceError(
                f'cannot alias {typename} to {alias_to}: '
                f'there is no {codec_str} codec for {alias_to}')

    def set_builtin_type_codec(self, typeoid, typename, typeschema, typekind,
                               alias_to, format=PG_FORMAT_ANY):
        self._set_builtin_type_codec(typeoid, typename, typeschema, typekind,
                                     alias_to, format)
        self.clear_type_cache()

    def clear_type_cache(self):
        self._derived_type_codecs.clear()

    def declare_fallback_codec(self, oid, name, schema):
        if oid <= MAXBUILTINOID:
            # This is a BKI type, for which asyncpg has no
            # defined codec.  This should only happen for newly
            # added builtin types, for which this version of
            # asyncpg is lacking support.
            #
            raise exceptions.UnsupportedClientFeatureError(
                f'unhandled standard data type {name!r} (OID {oid})')
        else:
            # This is a non-BKI type, and as such, has no
            # stable OID, so no possibility of a builtin codec.
            # In this case, fallback to text format.  Applications
            # can avoid this by specifying a codec for this type
            # using Connection.set_type_codec().
            #
            self._set_builtin_type_codec(oid, name, schema, 'scalar',
                                         TEXTOID, PG_FORMAT_TEXT)

            codec = self.get_codec(oid, PG_FORMAT_TEXT)

        return codec


# prepared_stmt.pyx

class PreparedStatementState(_protocol.PreparedStatementState):
    __slots__ = ()

    def _get_parameters(self):
        result = []
        for oid in self._parameters_desc:
            codec = self._settings.get_data_codec(oid)
            if codec is None:
                raise exceptions.InternalClientError(
                    'missing codec information for OID {}'.format(oid))
            result.append(apg_types.Type(
                oid, codec.name, codec.kind, codec.schema))

        return tuple(result)

    def _get_attributes(self):
        if not self._row_desc:
            return ()

        result = []
        for d in self._row_desc:
            name = d[0]
            oid = d[3]

            codec = self._settings.get_data_codec(oid)
            if codec is None:
                raise exceptions.InternalClientError(
                    'missing codec information for OID {}'.format(oid))

            name = name.decode(self._settings._encoding)

            result.append(
                apg_types.Attribute(name,
                    apg_types.Type(oid, codec.name, codec.kind, codec.schema)))

        return tuple(result)

    def _init_types(self):
        missing = set()

        if self._parameters_desc:
            for p_oid in self._parameters_desc:
                codec = self._settings.get_data_codec(p_oid)
                if codec is None or not codec.has_encoder():
                    missing.add(p_oid)

        if self._row_desc:
            for rdesc in self._row_desc:
                codec = self._settings.get_data_codec(rdesc[3])
                if codec is None or not codec.has_decoder():
                    missing.add(rdesc[3])

        return missing

    def _init_codecs(self):
        self._ensure_args_encoder()
        self._ensure_rows_decoder()

    def mark_unprepared(self):
        if self.name:
            raise exceptions.InternalClientError(
                "named prepared statements cannot be marked unprepared")
        self._mark_unprepared()

    def _ensure_rows_decoder(self):
        if self._have_cols_desc:
            return

        if self._cols_num == 0:
            self._set_rows_codecs((), {}, ())
            return

        cols_mapping = collections.OrderedDict()
        cols_names = []
        codecs = []
        for i, row in enumerate(self._row_desc):
            col_name = row[0].decode(self._settings._encoding)
            cols_mapping[col_name] = i
            cols_names.append(col_name)
            oid = row[3]
            codec = self._settings.get_data_codec(
                oid, ignore_custom_codec=self.ignore_custom_codec)
            if codec is None or not codec.has_decoder():
                raise exceptions.InternalClientError(
                    'no decoder for OID {}'.format(oid))

            codecs.append(codec)

        self._set_rows_codecs(codecs, cols_mapping, cols_names)

    def _ensure_args_encoder(self):
        codecs = []

        if self._args_num == 0 or self._have_args_codecs:
            return

        for p_oid in self._parameters_desc:
            codec = self._settings.get_data_codec(
                p_oid, ignore_custom_codec=self.ignore_custom_codec)
            if codec is None or not codec.has_encoder():
                raise exceptions.InternalClientError(
                    'no encoder for OID {}'.format(p_oid))

            codecs.append(codec)

        self._set_args_codecs(codecs)


# The errors of PreparedStatementState._encode_bind_msg.

def _bad_arguments(args, args_num, seqno):
    if not isinstance(args, (list, tuple)) and not hasattr(
            type(args), '__getitem__') or isinstance(args, dict):
        if seqno >= 0:
            raise exceptions.DataError(
                f'invalid input in executemany() argument sequence '
                f'element #{seqno}: expected a sequence, got '
                f'{type(args).__name__}'
            )
        else:
            # Non executemany() callers do not pass user input directly,
            # so bad input is a bug.
            raise exceptions.InternalClientError(
                f'Bind: expected a sequence, got {type(args).__name__}')

    if len(args) > 32767:
        raise exceptions.InterfaceError(
            'the number of query arguments cannot exceed 32767')

    num_args_passed = len(args)
    hint = 'Check the query against the passed list of arguments.'

    if args_num == 0:
        # If the server was expecting zero arguments, it is likely
        # that the user tried to parametrize a statement that does
        # not support parameters.
        hint += (r'  Note that parameters are supported only in'
                 r' SELECT, INSERT, UPDATE, DELETE, MERGE and VALUES'
                 r' statements, and will *not* work in statements '
                 r' like CREATE VIEW or DECLARE CURSOR.')

    raise exceptions.InterfaceError(
        'the server expects {x} argument{s} for this query, '
        '{y} {w} passed'.format(
            x=args_num, s='s' if args_num != 1 else '',
            y=num_args_passed,
            w='was' if num_args_passed == 1 else 'were'),
        hint=hint)


def _bad_argument(ex, idx, seqno, arg):
    try:
        raise ex
    except (AssertionError, exceptions.InternalClientError):
        # These are internal errors and should raise as-is.
        raise
    except exceptions.InterfaceError as e:
        # This is already a descriptive error, but annotate
        # with argument name for clarity.
        pos = f'${idx + 1}'
        if seqno >= 0:
            pos = (
                f'{pos} in element #{seqno} of'
                f' executemany() sequence'
            )
        raise e.with_msg(
            f'query argument {pos}: {e.args[0]}'
        ) from None
    except Exception as e:
        # Everything else is assumed to be an encoding error
        # due to invalid input.
        pos = f'${idx + 1}'
        if seqno >= 0:
            pos = (
                f'{pos} in element #{seqno} of'
                f' executemany() sequence'
            )
        value_repr = repr(arg)
        if len(value_repr) > 40:
            value_repr = value_repr[:40] + '...'

        raise exceptions.DataError(
            f'invalid input for query argument'
            f' {pos}: {value_repr} ({e})'
        ) from e


_protocol._set_helpers(_bad_arguments, _bad_argument)


# scram.pyx

class SCRAMAuthentication:
    """Contains the protocol for generating and a SCRAM hashed password.

    Since PostgreSQL 10, the option to hash passwords using the SCRAM-SHA-256
    method was added. This module follows the defined protocol, which can be
    referenced from here:

    https://www.postgresql.org/docs/current/sasl-authentication.html#SASL-SCRAM-SHA-256

    libpq references the following RFCs that it uses for implementation:

        * RFC 5802
        * RFC 5803
        * RFC 7677

    The protocol works as such:

    - A client connets to the server. The server requests the client to begin
    SASL authentication using SCRAM and presents a client with the methods it
    supports. At present, those are SCRAM-SHA-256, and, on servers that are
    built with OpenSSL and
    are PG11+, SCRAM-SHA-256-PLUS (which supports channel binding, more on that
    below)

    - The client sends a "first message" to the server, where it chooses which
    method to authenticate with, and sends, along with the method, an indication
    of channel binding (we disable for now), a nonce, and the username.
    (Technically, PostgreSQL ignores the username as it already has it from the
    initical connection, but we add it for completeness)

    - The server responds with a "first message" in which it extends the nonce,
    as well as a password salt and the number of iterations to hash the password
    with. The client validates that the new nonce contains the first part of the
    client's original nonce

    - The client generates a salted password, but does not sent this up to the
    server. Instead, the client follows the SCRAM algorithm (RFC5802) to
    generate a proof. This proof is sent aspart of a client "final message" to
    the server for it to validate.

    - The server validates the proof. If it is valid, the server sends a
    verification code for the client to verify that the server came to the same
    proof the client did. PostgreSQL immediately sends an AuthenticationOK
    response right after a valid negotiation. If the password the client
    provided was invalid, then authentication fails.

    (The beauty of this is that the salted password is never transmitted over
    the wire!)

    PostgreSQL 11 added support for the channel binding (i.e.
    SCRAM-SHA-256-PLUS) but to do some ongoing discussion, there is a conscious
    decision by several driver authors to not support it as of yet. As such, the
    channel binding parameter is hard-coded to "n" for now, but can be updated
    to support other channel binding methods in the future
    """
    AUTHENTICATION_METHODS = [b"SCRAM-SHA-256"]
    DEFAULT_CLIENT_NONCE_BYTES = 24
    DIGEST = hashlib.sha256
    REQUIREMENTS_CLIENT_FINAL_MESSAGE = ['client_channel_binding',
        'server_nonce']
    REQUIREMENTS_CLIENT_PROOF = ['password_iterations', 'password_salt',
        'server_first_message', 'server_nonce']
    SASLPREP_PROHIBITED = (
        stringprep.in_table_a1, # PostgreSQL treats this as prohibited
        stringprep.in_table_c12,
        stringprep.in_table_c21_c22,
        stringprep.in_table_c3,
        stringprep.in_table_c4,
        stringprep.in_table_c5,
        stringprep.in_table_c6,
        stringprep.in_table_c7,
        stringprep.in_table_c8,
        stringprep.in_table_c9,
    )

    def __init__(self, authentication_method):
        self.authentication_method = authentication_method
        self.authorization_message = None
        # channel binding is turned off for the time being
        self.client_channel_binding = b"n,,"
        self.client_first_message_bare = None
        self.client_nonce = None
        self.client_proof = None
        self.password_salt = None
        self.password_iterations = 0
        self.server_first_message = None
        self.server_key = None
        self.server_nonce = None

    def create_client_first_message(self, username):
        """Create the initial client message for SCRAM authentication"""
        self.client_nonce = \
            self._generate_client_nonce(self.DEFAULT_CLIENT_NONCE_BYTES)
        # set the client first message bare here, as it's used in a later step
        self.client_first_message_bare =  b"n=" + username.encode("utf-8") + \
            b",r=" + self.client_nonce
        # put together the full message here
        msg = bytes()
        msg += self.authentication_method + b"\0"
        client_first_message = self.client_channel_binding + \
            self.client_first_message_bare
        msg += (len(client_first_message)).to_bytes(4, byteorder='big') + \
            client_first_message
        return msg

    def create_client_final_message(self, password):
        """Create the final client message as part of SCRAM authentication"""
        if any([getattr(self, val) is None for val in
                self.REQUIREMENTS_CLIENT_FINAL_MESSAGE]):
            raise Exception(
                "you need values from server to generate a client proof")

        # normalize the password using the SASLprep algorithm in RFC 4013
        password = self._normalize_password(password)

        # generate the client proof
        self.client_proof = self._generate_client_proof(password=password)
        msg = bytes()
        msg += b"c=" + base64.b64encode(self.client_channel_binding) + \
            b",r=" + self.server_nonce + \
            b",p=" + base64.b64encode(self.client_proof)
        return msg

    def parse_server_first_message(self, server_response):
        """Parse the response from the first message from the server"""
        self.server_first_message = server_response
        try:
            self.server_nonce = re.search(b'r=([^,]+),',
                self.server_first_message).group(1)
        except IndexError:
            raise Exception("could not get nonce")
        if not self.server_nonce.startswith(self.client_nonce):
            raise Exception("invalid nonce")
        try:
            self.password_salt = re.search(b',s=([^,]+),',
                self.server_first_message).group(1)
        except IndexError:
            raise Exception("could not get salt")
        try:
            iterations = int(re.search(rb',i=(\d+),?',
                self.server_first_message).group(1))
        except (IndexError, TypeError, ValueError):
            raise Exception("could not get iterations")
        if iterations > 0x7fffffff:
            raise OverflowError("value too large to convert to int")
        self.password_iterations = iterations

    def verify_server_final_message(self, server_final_message):
        """Verify the final message from the server"""
        try:
            server_signature = re.search(b'v=([^,]+)',
                server_final_message).group(1)
        except IndexError:
            raise Exception("could not get server signature")

        verify_server_signature = hmac.new(self.server_key.digest(),
            self.authorization_message, self.DIGEST)
        # validate the server signature against the verifier
        return server_signature == base64.b64encode(
            verify_server_signature.digest())

    def _bytes_xor(self, a, b):
        """XOR two bytestrings together"""
        return bytes(a_i ^ b_i for a_i, b_i in zip(a, b))

    def _generate_client_nonce(self, num_bytes):
        token = secrets.token_bytes(num_bytes)

        return base64.b64encode(token)

    def _generate_client_proof(self, password):
        """need to ensure a server response exists, i.e. """
        if any([getattr(self, val) is None for val in
                self.REQUIREMENTS_CLIENT_PROOF]):
            raise Exception(
                "you need values from server to generate a client proof")
        # generate a salt password
        salted_password = self._generate_salted_password(password,
            self.password_salt, self.password_iterations)
        # client key is derived from the salted password
        client_key = hmac.new(salted_password, b"Client Key", self.DIGEST)
        # this allows us to compute the stored key that is residing on the server
        stored_key = self.DIGEST(client_key.digest())
        # as well as compute the server key
        self.server_key = hmac.new(salted_password, b"Server Key", self.DIGEST)
        # build the authorization message that will be used in the
        # client signature
        # the "c=" portion is for the channel binding, but this is not
        # presently implemented
        self.authorization_message = self.client_first_message_bare + b"," + \
            self.server_first_message + b",c=" + \
            base64.b64encode(self.client_channel_binding) + \
            b",r=" +  self.server_nonce
        # sign!
        client_signature = hmac.new(stored_key.digest(),
            self.authorization_message, self.DIGEST)
        # and the proof
        return self._bytes_xor(client_key.digest(), client_signature.digest())

    def _generate_salted_password(self, password, salt, iterations):
        """This follows the "Hi" algorithm specified in RFC5802"""
        # convert the password to a binary string - UTF8 is safe for SASL
        # (though there are SASLPrep rules)
        p = password.encode("utf8")
        # the salt needs to be base64 decoded -- full binary must be used
        s = base64.b64decode(salt)
        # hashlib.pbkdf2_hmac is PBKDF2-HMAC-SHA256: the same output as the
        # Python loop this replaces, computed in C.  SHA-256 is hardcoded
        # because SCRAM-SHA-256 is the only method this class supports.
        return hashlib.pbkdf2_hmac("sha256", p, s, iterations)

    def _normalize_password(self, original_password):
        """Normalize the password using the SASLprep from RFC4013"""
        # Note: Per the PostgreSQL documentation, PostgreSWL does not require
        # UTF-8 to be used for the password, but will perform SASLprep on the
        # password regardless.
        # If the password is not valid UTF-8, PostgreSQL will then **not** use
        # SASLprep processing.
        # If the password fails SASLprep, the password should still be sent
        # See: https://www.postgresql.org/docs/current/sasl-authentication.html
        # and
        # https://git.postgresql.org/gitweb/?p=postgresql.git;a=blob;f=src/common/saslprep.c
        # using the `pg_saslprep` function
        normalized_password = original_password
        # if the original password is an ASCII string or fails to encode as a
        # UTF-8 string, then no further action is needed
        try:
            original_password.encode("ascii")
        except UnicodeEncodeError:
            pass
        else:
            return original_password

        # Step 1 of SASLPrep: Map. Per the algorithm, we map non-ascii space
        # characters to ASCII spaces (\x20 or \u0020, but we will use ' ') and
        # commonly mapped to nothing characters are removed
        # Table C.1.2 -- non-ASCII spaces
        # Table B.1 -- "Commonly mapped to nothing"
        normalized_password = "".join(
            ' ' if stringprep.in_table_c12(c) else c
            for c in tuple(normalized_password) if not stringprep.in_table_b1(c)
        )

        # If at this point the password is empty, PostgreSQL uses the original
        # password
        if not normalized_password:
            return original_password

        # Step 2 of SASLPrep: Normalize. Normalize the password using the
        # Unicode normalization algorithm to NFKC form
        normalized_password = unicodedata.normalize('NFKC', normalized_password)

        # If the password is not empty, PostgreSQL uses the original password
        if not normalized_password:
            return original_password

        normalized_password_tuple = tuple(normalized_password)

        # Step 3 of SASLPrep: Prohobited characters. If PostgreSQL detects any
        # of the prohibited characters in SASLPrep, it will use the original
        # password
        # We also include "unassigned code points" in the prohibited character
        # category as PostgreSQL does the same
        for c in normalized_password_tuple:
            if any(
                in_prohibited_table(c)
                for in_prohibited_table in self.SASLPREP_PROHIBITED
            ):
                return original_password

        # Step 4 of SASLPrep: Bi-directional characters. PostgreSQL follows the
        # rules for bi-directional characters laid on in RFC3454 Sec. 6 which
        # are:
        # 1. Characters in RFC 3454 Sec 5.8 are prohibited (C.8)
        # 2. If a string contains a RandALCat character, it cannot containy any
        #    LCat character
        # 3. If the string contains any RandALCat character, an RandALCat
        #    character must be the first and last character of the string
        # RandALCat characters are found in table D.1, whereas LCat are in D.2
        if any(stringprep.in_table_d1(c) for c in normalized_password_tuple):
            # if the first character or the last character are not in D.1,
            # return the original password
            if not (stringprep.in_table_d1(normalized_password_tuple[0]) and
                    stringprep.in_table_d1(normalized_password_tuple[-1])):
                return original_password

            # if any characters are in D.2, use the original password
            if any(
                stringprep.in_table_d2(c) for c in normalized_password_tuple
            ):
                return original_password

        # return the normalized password
        return normalized_password

# coreproto.pyx, coreproto.pxd

CONNECTION_OK = 1
CONNECTION_BAD = 2
CONNECTION_STARTED = 3           # Waiting for connection to be made.

PROTOCOL_IDLE = 0

PROTOCOL_FAILED = 1
PROTOCOL_ERROR_CONSUME = 2
PROTOCOL_CANCELLED = 3
PROTOCOL_TERMINATING = 4

PROTOCOL_AUTH = 10
PROTOCOL_PREPARE = 11
PROTOCOL_BIND_EXECUTE = 12
PROTOCOL_BIND_EXECUTE_MANY = 13
PROTOCOL_CLOSE_STMT_PORTAL = 14
PROTOCOL_SIMPLE_QUERY = 15
PROTOCOL_EXECUTE = 16
PROTOCOL_BIND = 17
PROTOCOL_COPY_OUT = 18
PROTOCOL_COPY_OUT_DATA = 19
PROTOCOL_COPY_OUT_DONE = 20
PROTOCOL_COPY_IN = 21
PROTOCOL_COPY_IN_DATA = 22

AUTH_SUCCESSFUL = 0
AUTH_REQUIRED_KERBEROS = 2
AUTH_REQUIRED_PASSWORD = 3
AUTH_REQUIRED_PASSWORDMD5 = 5
AUTH_REQUIRED_SCMCRED = 6
AUTH_REQUIRED_GSS = 7
AUTH_REQUIRED_GSS_CONTINUE = 8
AUTH_REQUIRED_SSPI = 9
AUTH_REQUIRED_SASL = 10
AUTH_SASL_CONTINUE = 11
AUTH_SASL_FINAL = 12

RESULT_OK = 1
RESULT_FAILED = 2

AUTH_METHOD_NAME = {
    AUTH_REQUIRED_KERBEROS: 'kerberosv5',
    AUTH_REQUIRED_PASSWORD: 'password',
    AUTH_REQUIRED_PASSWORDMD5: 'md5',
    AUTH_REQUIRED_GSS: 'gss',
    AUTH_REQUIRED_SASL: 'scram-sha-256',
    AUTH_REQUIRED_SSPI: 'sspi',
}


def _build_message(mtype, data):
    return mtype + (len(data) + 4).to_bytes(4, 'big') + data


SYNC_MESSAGE = _build_message(b'S', b'')
FLUSH_MESSAGE = _build_message(b'H', b'')



# protocol.pyx, with the authentication of coreproto.pyx

NO_TIMEOUT = object()


class BaseProtocol(CoreProtocol):
    __slots__ = (
        '_address',
        '_cancel_sent_waiter',
        '_cancel_waiter',
        '_closing',
        '_con_params',
        '_conref',
        '_create_future',
        '_gss_ctx',
        '_is_reading',
        '_is_ssl',
        '_last_query',
        '_loop',
        '_password',
        '_queries_count',
        '_record_class',
        '_return_extra',
        '_scram',
        '_auth_msg',
        '_auth_received',
        '_settings',
        '_timeout_handle',
        '_user',
        '_waiter',
        '_writing_allowed',
    )

    def __init__(self, addr, connected_fut, con_params, record_class, loop):
        # type of `con_params` is `_ConnectionParameters`
        self._address = addr
        self._user = con_params.user
        self._password = con_params.password
        self._auth_msg = None
        self._con_params = con_params
        self._auth_received = False
        # type of `scram` is `SCRAMAuthentcation`
        self._scram = None
        # type of `gss_ctx` is `gssapi.SecurityContext` or
        # `sspilib.SecurityContext`
        self._gss_ctx = None

        self._loop = loop
        self._waiter = connected_fut
        self._cancel_waiter = None
        self._cancel_sent_waiter = None
        self._conref = None

        self._settings = ConnectionSettings((addr, con_params.database))
        self._record_class = record_class

        self._return_extra = False

        self._last_query = None

        self._closing = False
        self._is_reading = True
        self._writing_allowed = asyncio.Event()
        self._writing_allowed.set()

        self._timeout_handle = None

        self._queries_count = 0

        self._is_ssl = False

        try:
            self._create_future = loop.create_future
        except AttributeError:
            self._create_future = self._create_future_fallback

    @property
    def queries_count(self):
        return self._queries_count

    def set_connection(self, connection):
        self._conref = weakref.ref(connection)

    def _get_connection(self):
        if self._conref is not None:
            return self._conref()
        else:
            return None

    def get_server_pid(self):
        return self.backend_pid

    def get_settings(self):
        return self._settings

    def get_record_class(self):
        return self._record_class

    def _resume_reading(self):
        if not self._is_reading:
            self._is_reading = True
            self._transport.resume_reading()

    def _pause_reading(self):
        if self._is_reading:
            self._is_reading = False
            self._transport.pause_reading()

    async def prepare(self, stmt_name, query, timeout,
                      *,
                      state=None,
                      ignore_custom_codec=False,
                      record_class):
        timeout = self._get_timeout_impl(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()

        waiter = self._new_waiter(timeout)
        # The original returns the result of the waiter in the finally clause
        # of this statement, which drops any exception.
        try:
            try:
                self._prepare_and_describe(stmt_name, query)  # network op
                self._last_query = query
                if state is None:
                    state = PreparedStatementState(
                        stmt_name, query, self._settings, record_class,
                        ignore_custom_codec)
                self._statement = state
            except Exception as ex:
                waiter.set_exception(ex)
                self._coreproto_error()
        except BaseException:
            pass
        return await waiter

    async def bind_execute(
        self,
        state,
        args,
        portal_name,
        limit,
        return_extra,
        timeout,
    ):
        timeout = self._get_timeout_impl(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()
        args_buf = state._encode_bind_msg(args)

        waiter = self._new_waiter(timeout)
        try:
            try:
                if not state.prepared:
                    self._send_parse_message(state.name, state.query)

                self._bind_execute(
                    portal_name,
                    state.name,
                    args_buf,
                    limit)  # network op

                self._last_query = state.query
                self._statement = state
                self._return_extra = return_extra
                self._queries_count += 1
            except Exception as ex:
                waiter.set_exception(ex)
                self._coreproto_error()
        except BaseException:
            pass
        return await waiter

    async def bind_execute_many(
        self,
        state,
        args,
        portal_name,
        timeout,
        return_rows,
    ):
        timeout = self._get_timeout_impl(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()
        timer = Timer(timeout)

        # Make sure the argument sequence is encoded lazily with
        # this generator expression to keep the memory pressure under
        # control. Not a generator expression as in the original: that one
        # asks args for its iterator at once when Python runs it, and only at
        # the first item when it is compiled with Cython.
        def data_gen():
            for i, b in enumerate(args):
                yield state._encode_bind_msg(b, i)

        arg_bufs = data_gen()

        waiter = self._new_waiter(timeout)
        try:
            try:
                if not state.prepared:
                    self._send_parse_message(state.name, state.query)

                more = self._bind_execute_many(
                    portal_name,
                    state.name,
                    arg_bufs,
                    return_rows)  # network op

                self._last_query = state.query
                self._statement = state
                self._return_extra = False
                self._queries_count += 1

                while more:
                    with timer:
                        await compat.wait_for(
                            self._writing_allowed.wait(),
                            timeout=timer.get_remaining_budget())
                        # On Windows the above event somehow won't allow
                        # context switch, so forcing one with sleep(0) here
                        await asyncio.sleep(0)
                    if not timer.has_budget_greater_than(0):
                        raise asyncio.TimeoutError
                    more = self._bind_execute_many_more()  # network op

            except asyncio.TimeoutError as e:
                self._bind_execute_many_fail(e)  # network op

            except Exception as ex:
                waiter.set_exception(ex)
                self._coreproto_error()
        except BaseException:
            pass
        return await waiter

    async def bind(self, state, args, portal_name, timeout):

        timeout = self._get_timeout_impl(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()
        args_buf = state._encode_bind_msg(args)

        waiter = self._new_waiter(timeout)
        try:
            try:
                if not state.prepared:
                    self._send_parse_message(state.name, state.query)

                self._bind(
                    portal_name,
                    state.name,
                    args_buf)  # network op

                self._last_query = state.query
                self._statement = state
            except Exception as ex:
                waiter.set_exception(ex)
                self._coreproto_error()
        except BaseException:
            pass
        return await waiter

    async def execute(self, state, portal_name, limit, return_extra, timeout):

        timeout = self._get_timeout_impl(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()

        waiter = self._new_waiter(timeout)
        try:
            try:
                self._execute(
                    portal_name,
                    limit)  # network op

                self._last_query = state.query
                self._statement = state
                self._return_extra = return_extra
                self._queries_count += 1
            except Exception as ex:
                waiter.set_exception(ex)
                self._coreproto_error()
        except BaseException:
            pass
        return await waiter

    async def close_portal(self, portal_name, timeout):

        timeout = self._get_timeout_impl(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()

        waiter = self._new_waiter(timeout)
        try:
            try:
                self._close(
                    portal_name,
                    True)  # network op
            except Exception as ex:
                waiter.set_exception(ex)
                self._coreproto_error()
        except BaseException:
            pass
        return await waiter

    async def query(self, query, timeout):
        timeout = self._get_timeout(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()

        waiter = self._new_waiter(timeout)
        try:
            try:
                self._simple_query(query)  # network op
                self._last_query = query
                self._queries_count += 1
            except Exception as ex:
                waiter.set_exception(ex)
                self._coreproto_error()
        except BaseException:
            pass
        return await waiter

    async def copy_out(self, copy_stmt, sink, timeout):
        timeout = self._get_timeout_impl(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()

        timer = Timer(timeout)

        # The copy operation is guarded by a single timeout
        # on the top level.
        waiter = self._new_waiter(timer.get_remaining_budget())

        self._copy_out(copy_stmt)

        try:
            while True:
                self._resume_reading()

                with timer:
                    buffer, done, status_msg = await waiter

                # buffer will be empty if CopyDone was received apart from
                # the last CopyData message.
                if buffer:
                    try:
                        with timer:
                            await compat.wait_for(
                                sink(buffer),
                                timeout=timer.get_remaining_budget())
                    except (Exception, asyncio.CancelledError):
                        # Abort the COPY operation on any error in
                        # output sink.
                        self._request_cancel()
                        # Make asyncio shut up about unretrieved
                        # QueryCanceledError
                        waiter.add_done_callback(lambda f: f.exception())
                        raise

                # done will be True upon receipt of CopyDone.
                if done:
                    break

                waiter = self._new_waiter(timer.get_remaining_budget())

        finally:
            self._resume_reading()

        return status_msg

    async def copy_in(self, copy_stmt, reader, data,
                      records, record_stmt, timeout):
        timeout = self._get_timeout_impl(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()

        timer = Timer(timeout)

        waiter = self._new_waiter(timer.get_remaining_budget())

        # Initiate COPY IN.
        self._copy_in(copy_stmt)

        try:
            if record_stmt is not None:
                # copy_in_records in binary mode
                wbuf = WriteBuffer()
                # Signature, the flags field, no header extension
                wbuf._write_bytes(_COPY_SIGNATURE + bytes(8))

                record_stmt._ensure_rows_decoder()

                codecs = record_stmt._rows_codecs
                len(codecs)  # TypeError for a statement without columns

                for codec in codecs:
                    if (not codec.has_encoder() or
                            codec.format != PG_FORMAT_BINARY):
                        raise apg_exc.InternalClientError(
                            'no binary format encoder for '
                            'type {} (OID {})'.format(codec.name, codec.oid))

                if isinstance(records, collections.abc.AsyncIterable):
                    async for row in records:
                        size = record_stmt._encode_row(wbuf, row)

                        if size >= _COPY_BUFFER_SIZE:
                            with timer:
                                await self._writing_allowed.wait()
                            self._write_copy_data_msg(wbuf)
                            wbuf = WriteBuffer()
                else:
                    for row in records:
                        size = record_stmt._encode_row(wbuf, row)

                        if size >= _COPY_BUFFER_SIZE:
                            with timer:
                                await self._writing_allowed.wait()
                            self._write_copy_data_msg(wbuf)
                            wbuf = WriteBuffer()

                # End of binary copy.
                wbuf._write_bytes(b'\xff\xff')
                self._write_copy_data_msg(wbuf)

            elif reader is not None:
                try:
                    aiter = reader.__aiter__
                except AttributeError:
                    raise TypeError('reader is not an asynchronous iterable')
                else:
                    iterator = aiter()

                try:
                    while True:
                        # We rely on protocol flow control to moderate the
                        # rate of data messages.
                        with timer:
                            await self._writing_allowed.wait()
                        with timer:
                            chunk = await compat.wait_for(
                                iterator.__anext__(),
                                timeout=timer.get_remaining_budget())
                        self._write_copy_data_msg(chunk)
                except builtins.StopAsyncIteration:
                    pass
            else:
                # Buffer passed in directly.
                await self._writing_allowed.wait()
                self._write_copy_data_msg(data)

        except asyncio.TimeoutError:
            self._write_copy_fail_msg('TimeoutError')
            self._on_timeout(self._waiter)
            try:
                await waiter
            except TimeoutError:
                raise
            else:
                raise apg_exc.InternalClientError('TimoutError was not raised')

        except (Exception, asyncio.CancelledError):
            # CopyFail is limited to 10000 bytes, including its length and
            # trailing NUL. Use a fixed reason so formatting or encoding the
            # application exception cannot break COPY cleanup. The original
            # exception is re-raised below.
            self._write_copy_fail_msg(
                'COPY aborted due to an exception in input generator')
            self._request_cancel()
            # Make asyncio shut up about unretrieved QueryCanceledError
            waiter.add_done_callback(lambda f: f.exception())
            raise

        self._write_copy_done_msg()

        status_msg = await waiter

        return status_msg

    async def close_statement(self, state, timeout):
        timeout = self._get_timeout_impl(timeout)
        timeout = await self._wait_for_cancellation(timeout)

        self._check_state()

        if state.refs != 0:
            raise apg_exc.InternalClientError(
                'cannot close prepared statement; refs == {} != 0'.format(
                    state.refs))

        waiter = self._new_waiter(timeout)
        try:
            try:
                self._close(state.name, False)  # network op
                state.mark_closed()
            except Exception as ex:
                waiter.set_exception(ex)
                self._coreproto_error()
        except BaseException:
            pass
        return await waiter

    def is_closed(self):
        return self._closing

    def is_connected(self):
        return not self._closing and self._con_status == CONNECTION_OK

    def abort(self):
        # Always finish pending cancel waiters. close() sets closing=True
        # before awaiting them, so a later abort() must still unblock
        # those futures and drop the transport.
        self._complete_cancel_waiters()
        if self._closing:
            if self._transport is not None:
                transport = self._transport
                self._transport = None
                transport.abort()
            return
        self._closing = True
        self._handle_waiter_on_connection_lost(None)
        self._terminate()
        self._transport.abort()
        self._transport = None

    async def close(self, timeout):
        if self._closing:
            return

        self._closing = True
        close_waiter = None
        try:
            timeout = self._get_timeout_impl(timeout)
            # Cancellation and the final disconnect share one deadline.
            async with compat.timeout(timeout):
                await self._drain_cancels()

                # Transport loss completes the cancellation futures too.
                # There will be no further disconnect notification to await.
                if (self._con_status != CONNECTION_OK or
                        self._transport is None):
                    return

                assert self._waiter is None

                # The timeout context also covers errors while sending
                # Terminate; do not start a separate query timeout timer.
                close_waiter = self._new_waiter(None)
                self._terminate()
                try:
                    await close_waiter
                except ConnectionResetError:
                    # On Windows the transport may raise this instead of
                    # calling protocol.connection_lost().
                    pass
        finally:
            if close_waiter is not None and not close_waiter.done():
                close_waiter.cancel()
            if self._timeout_handle is not None:
                self._timeout_handle.cancel()
                self._timeout_handle = None
            self._handle_waiter_on_connection_lost(None)
            if self._transport is not None:
                transport = self._transport
                self._transport = None
                transport.abort()

    def _request_cancel(self):
        self._cancel_waiter = self._create_future()
        self._cancel_sent_waiter = self._create_future()

        con = self._get_connection()
        if con is not None:
            # if 'con' is None it means that the connection object has been
            # garbage collected and that the transport will soon be aborted.
            con._cancel_current_command(
                self._cancel_sent_waiter, self._cancel_waiter)
        else:
            self._loop.call_exception_handler({
                'message': 'asyncpg.Protocol has no reference to its '
                           'Connection object and yet a cancellation '
                           'was requested. Please report this at '
                           'github.com/magicstack/asyncpg.'
            })
            self.abort()

        if self._state == PROTOCOL_PREPARE:
            # we need to send a SYNC to server if we cancel during the PREPARE
            # phase because the PREPARE sequence does not send a SYNC itself.
            # we cannot send this extra SYNC if we are not in PREPARE phase,
            # because then we would issue two SYNCs and we would get two
            # ReadyForQuery replies, which our current state machine
            # implementation cannot handle
            self._write(SYNC_MESSAGE)
        self._set_state(PROTOCOL_CANCELLED)

    def _on_timeout(self, fut):
        if self._waiter is not fut or fut.done() or \
                self._cancel_waiter is not None or \
                self._timeout_handle is None:
            return
        self._request_cancel()
        self._waiter.set_exception(asyncio.TimeoutError())

    def _on_waiter_completed(self, fut):
        if self._timeout_handle:
            self._timeout_handle.cancel()
            self._timeout_handle = None
        if fut is not self._waiter or self._cancel_waiter is not None:
            return
        if fut.cancelled():
            self._request_cancel()

    def _create_future_fallback(self):
        return asyncio.Future(loop=self._loop)

    def _complete_cancel_waiters(self):
        if (self._cancel_sent_waiter is not None and
                not self._cancel_sent_waiter.done()):
            self._cancel_sent_waiter.set_result(None)
        self._cancel_sent_waiter = None
        if self._cancel_waiter is not None and not self._cancel_waiter.done():
            self._cancel_waiter.set_result(None)
        self._cancel_waiter = None

    async def _drain_cancels(self):
        await self._wait_for_cancellation()
        if self._waiter is not None:
            # If there is a query running, cancel it
            self._request_cancel()
            await self._wait_for_cancellation()

    def _handle_waiter_on_connection_lost(self, cause):
        if self._waiter is not None and not self._waiter.done():
            msg = 'connection was closed in the middle of operation'
            if (self._result_type == RESULT_FAILED and
                    isinstance(self._result, dict)):
                # The server sent an ErrorResponse and then closed the
                # connection without a ReadyForQuery (a FATAL error, or
                # pgbouncer's query_wait_timeout).  Do not lose it.
                server_exc = apg_exc_base.PostgresError.new(
                    self._result, query=self._last_query)
                if cause is not None:
                    server_exc.__cause__ = cause
                cause = server_exc
                msg = '{}: {}'.format(msg, server_exc.args[0])
            exc = apg_exc.ConnectionDoesNotExistError(msg)
            if cause is not None:
                exc.__cause__ = cause
            self._waiter.set_exception(exc)
        self._waiter = None
        self._complete_cancel_waiters()

    def _set_server_parameter(self, name, val):
        self._settings.add_setting(name, val)

    def _get_timeout(self, timeout):
        if timeout is not None:
            try:
                if type(timeout) is bool:
                    raise ValueError
                timeout = float(timeout)
            except ValueError:
                raise ValueError(
                    'invalid timeout value: expected non-negative float '
                    '(got {!r})'.format(timeout)) from None

        return self._get_timeout_impl(timeout)

    def _get_timeout_impl(self, timeout):
        if timeout is None:
            timeout = self._get_connection()._config.command_timeout
        elif timeout is NO_TIMEOUT:
            timeout = None
        else:
            timeout = float(timeout)

        if timeout is not None and timeout <= 0:
            raise asyncio.TimeoutError()
        return timeout

    def _check_state(self):
        if self._cancel_waiter is not None:
            raise apg_exc.InterfaceError(
                'cannot perform operation: another operation is cancelling')
        if self._closing:
            raise apg_exc.InterfaceError(
                'cannot perform operation: connection is closed')
        if self._waiter is not None or self._timeout_handle is not None:
            raise apg_exc.InterfaceError(
                'cannot perform operation: another operation is in progress')

    def _is_cancelling(self):
        return (
            self._cancel_waiter is not None or
            self._cancel_sent_waiter is not None
        )

    async def _wait_for_cancellation(self, timeout=None):
        if not self._is_cancelling():
            return timeout

        started = self._loop.time()
        try:
            async with compat.timeout(timeout):
                if self._cancel_sent_waiter is not None:
                    await asyncio.shield(self._cancel_sent_waiter)
                    self._cancel_sent_waiter = None
                if self._cancel_waiter is not None:
                    await asyncio.shield(self._cancel_waiter)
        except asyncio.TimeoutError:
            # The old query may still be running.  A new query cannot use
            # this connection unless the cancellation is acknowledged.
            con = self._get_connection()
            if con is not None:
                con.terminate()
            else:
                self.abort()
            raise

        if timeout is not None:
            timeout -= self._loop.time() - started
            if timeout <= 0:
                raise asyncio.TimeoutError()
        return timeout

    def _coreproto_error(self):
        try:
            if self._waiter is not None:
                if not self._waiter.done():
                    raise apg_exc.InternalClientError(
                        'waiter is not done while handling critical '
                        'protocol error')
                self._waiter = None
        finally:
            self.abort()

    def _new_waiter(self, timeout):
        if self._waiter is not None:
            raise apg_exc.InterfaceError(
                'cannot perform operation: another operation is in progress')
        self._waiter = self._create_future()
        if timeout is not None:
            self._timeout_handle = self._loop.call_later(
                timeout, self._on_timeout, self._waiter)
        self._waiter.add_done_callback(self._on_waiter_completed)
        return self._waiter

    def _on_result__prepare(self, waiter):
        if self._result_param_desc is not None:
            self._statement._set_args_desc(self._result_param_desc)
        if self._result_row_desc is not None:
            self._statement._set_row_desc(self._result_row_desc)
        waiter.set_result(self._statement)

    def _on_result__bind_and_exec(self, waiter):
        if self._return_extra:
            waiter.set_result((
                self._result,
                self._result_status_msg,
                self._result_execute_completed))
        else:
            waiter.set_result(self._result)

    def _on_result__copy_out(self, waiter):
        copy_done = self._state == PROTOCOL_COPY_OUT_DONE
        if copy_done:
            status_msg = self._result_status_msg.decode(self._encoding)
        else:
            status_msg = None

        # We need to put some backpressure on Postgres
        # here in case the sink is slow to process the output.
        self._pause_reading()

        waiter.set_result((self._result, copy_done, status_msg))

    def _dispatch_result(self):
        waiter = self._waiter
        self._waiter = None

        if waiter.cancelled():
            return

        if waiter.done():
            raise apg_exc.InternalClientError('_on_result: waiter is done')

        if self._result_type == RESULT_FAILED:
            if isinstance(self._result, dict):
                exc = apg_exc_base.PostgresError.new(
                    self._result, query=self._last_query)
            else:
                exc = self._result
            waiter.set_exception(exc)
            return

        try:
            state = self._state

            if state == PROTOCOL_AUTH:
                waiter.set_result(True)

            elif state == PROTOCOL_PREPARE:
                self._on_result__prepare(waiter)

            elif state in (PROTOCOL_BIND_EXECUTE, PROTOCOL_BIND_EXECUTE_MANY,
                           PROTOCOL_EXECUTE):
                self._on_result__bind_and_exec(waiter)

            elif state in (PROTOCOL_BIND, PROTOCOL_CLOSE_STMT_PORTAL):
                waiter.set_result(self._result)

            elif state in (PROTOCOL_SIMPLE_QUERY, PROTOCOL_COPY_IN_DATA):
                waiter.set_result(
                    self._result_status_msg.decode(self._encoding))

            elif state in (PROTOCOL_COPY_OUT_DATA, PROTOCOL_COPY_OUT_DONE):
                self._on_result__copy_out(waiter)

            elif state == PROTOCOL_TERMINATING:
                # We are waiting for the connection to drop, so
                # ignore any stray results at this point.
                pass

            else:
                raise apg_exc.InternalClientError(
                    'got result for unknown protocol state {}'.
                    format(state))

        except Exception as exc:
            waiter.set_exception(exc)

    def _on_result(self):
        if self._timeout_handle is not None:
            self._timeout_handle.cancel()
            self._timeout_handle = None

        if self._cancel_waiter is not None:
            # We have received the result of a cancelled command.
            if not self._cancel_waiter.done():
                # The cancellation future might have been cancelled
                # by the cancellation of the entire task running the query.
                self._cancel_waiter.set_result(None)
            self._cancel_waiter = None
            if self._waiter is not None and self._waiter.done():
                self._waiter = None
            if self._waiter is None:
                return

        try:
            self._dispatch_result()
        finally:
            self._statement = None
            self._last_query = None
            self._return_extra = False

    def _on_notice(self, parsed):
        con = self._get_connection()
        if con is not None:
            con._process_log_message(parsed, self._last_query)

    def _on_notification(self, pid, channel, payload):
        con = self._get_connection()
        if con is not None:
            con._process_notification(pid, channel, payload)

    def _on_connection_lost(self, exc):
        if self._closing:
            # The connection was lost because
            # Protocol.close() was called
            if self._waiter is not None and not self._waiter.done():
                if exc is None:
                    self._waiter.set_result(None)
                else:
                    self._waiter.set_exception(exc)
            self._waiter = None
            self._complete_cancel_waiters()
        else:
            # The connection was lost because it was
            # terminated or due to another error;
            # Throw an error in any awaiting waiter.
            self._closing = True
            # Cleanup the connection resources, including, possibly,
            # releasing the pool holder.
            con = self._get_connection()
            if con is not None:
                con._cleanup()
            self._handle_waiter_on_connection_lost(exc)

    def _bind_execute_many_fail(self, error, first=False):
        self._result_type = RESULT_FAILED
        self._result = error
        if first:
            self._push_result()
        elif self.is_in_transaction():
            # we're in an explicit transaction, just SYNC
            self._write(SYNC_MESSAGE)
        else:
            # In an implicit transaction, if `ignore_till_sync` is set,
            # `ROLLBACK` will be ignored and `Sync` will restore the state;
            # or the transaction will be rolled back with a warning saying
            # that there was no transaction, but rollback is done anyway,
            # so we could safely ignore this warning.
            # GOTCHA: cannot use simple query message here, because it is
            # ignored if `ignore_till_sync` is set.
            self._send_rollback()

    # The connection and the authentication:

    def _connect(self):
        if self._con_status != CONNECTION_BAD:
            raise apg_exc.InternalClientError('already connected')

        self._set_state(PROTOCOL_AUTH)
        self._con_status = CONNECTION_STARTED

        # Assemble a startup message
        encoding = self._encoding

        # protocol version
        buf = bytearray(b'\0\3\0\0')

        def write_str(string):
            if string is not None and type(string) is not str:
                raise TypeError(
                    f'Expected str, got {type(string).__name__}')
            buf.extend(string.encode(encoding))
            buf.append(0)

        write_str('client_encoding')
        write_str("'{}'".format(encoding))

        write_str('user')
        write_str(self._con_params.user)

        write_str('database')
        write_str(self._con_params.database)

        if self._con_params.server_settings is not None:
            for k, v in self._con_params.server_settings.items():
                write_str(k)
                write_str(v)

        buf.append(0)

        # Send the buffer
        self._write((len(buf) + 4).to_bytes(4, 'big') + bytes(buf))

    def _process_authentication(self):
        # Authentication...
        try:
            self._parse_msg_authentication()
        except Exception as ex:
            # Exception in authentication parsing code
            # is usually either malformed authentication data
            # or missing support for cryptographic primitives
            # in the hashlib module.
            self._result_type = RESULT_FAILED
            self._result = apg_exc.InternalClientError(
                f"unexpected error while performing authentication: {ex}")
            self._result.__cause__ = ex
            self._con_status = CONNECTION_BAD
            self._push_result()
        else:
            if self._result_type != RESULT_OK:
                self._con_status = CONNECTION_BAD
                self._push_result()

            elif self._auth_msg is not None:
                # Server wants us to send auth data, so do that.
                self._write(self._auth_msg)
                self._auth_msg = None

    def _parse_msg_authentication(self):
        buffer = self._buffer

        status = buffer._read_int32()

        if status == AUTH_SUCCESSFUL:
            # AuthenticationOk
            self._auth_received = True
            self._result_type = RESULT_OK

        elif status == AUTH_REQUIRED_PASSWORD:
            # AuthenticationCleartextPassword
            self._result_type = RESULT_OK
            self._auth_msg = self._auth_password_message_cleartext()

        elif status == AUTH_REQUIRED_PASSWORDMD5:
            # AuthenticationMD5Password
            # Note: MD5 salt is passed as a four-byte sequence
            md5_salt = buffer._read_bytes(4)
            self._auth_msg = self._auth_password_message_md5(md5_salt)

        elif status == AUTH_REQUIRED_SASL:
            # AuthenticationSASL
            # This requires making additional requests to the server in order
            # to follow the SCRAM protocol defined in RFC 5802.
            # get the SASL authentication methods that the server is providing
            sasl_auth_methods = []
            unsupported_sasl_auth_methods = []
            # determine if the advertised authentication methods are supported,
            # and if so, add them to the list
            auth_method = buffer._read_null_str()
            while auth_method:
                if auth_method in SCRAMAuthentication.AUTHENTICATION_METHODS:
                    sasl_auth_methods.append(auth_method)
                else:
                    unsupported_sasl_auth_methods.append(auth_method)
                auth_method = buffer._read_null_str()

            # if none of the advertised authentication methods are supported,
            # raise an error
            # otherwise, initialize the SASL authentication exchange
            if not sasl_auth_methods:
                unsupported_sasl_auth_methods = [
                    m.decode("ascii") for m in unsupported_sasl_auth_methods]
                self._result_type = RESULT_FAILED
                self._result = apg_exc.InterfaceError(
                    'unsupported SASL Authentication methods requested by the '
                    'server: {!r}'.format(
                        ", ".join(unsupported_sasl_auth_methods)))
            else:
                self._auth_msg = self._auth_password_message_sasl_initial(
                    sasl_auth_methods)

        elif status == AUTH_SASL_CONTINUE:
            # AUTH_SASL_CONTINUE
            # this requeires sending the second part of the SASL exchange, where
            # the client parses information back from the server and determines
            # if this is valid.
            # The client builds a challenge response to the server
            server_response = buffer._consume_message()
            self._auth_msg = self._auth_password_message_sasl_continue(
                server_response)

        elif status == AUTH_SASL_FINAL:
            # AUTH_SASL_FINAL
            server_response = buffer._consume_message()
            if not self._scram.verify_server_final_message(server_response):
                self._result_type = RESULT_FAILED
                self._result = apg_exc.InterfaceError(
                    'could not verify server signature for '
                    'SCRAM authentication: scram-sha-256',
                )
            self._scram = None

        elif status in (AUTH_REQUIRED_GSS, AUTH_REQUIRED_SSPI):
            # AUTH_REQUIRED_SSPI is the same as AUTH_REQUIRED_GSS, except that
            # it uses protocol negotiation with SSPI clients. Both methods use
            # AUTH_REQUIRED_GSS_CONTINUE for subsequent authentication steps.
            if self._gss_ctx is not None:
                self._result_type = RESULT_FAILED
                self._result = apg_exc.InterfaceError(
                    'duplicate GSSAPI/SSPI authentication request')
            else:
                if self._con_params.gsslib == 'gssapi':
                    self._auth_gss_init_gssapi()
                else:
                    self._auth_gss_init_sspi(status == AUTH_REQUIRED_SSPI)
                self._auth_msg = self._auth_gss_step(None)

        elif status == AUTH_REQUIRED_GSS_CONTINUE:
            server_response = buffer._consume_message()
            self._auth_msg = self._auth_gss_step(server_response)

        else:
            self._result_type = RESULT_FAILED
            self._result = apg_exc.InterfaceError(
                'unsupported authentication method requested by the '
                'server: {!r}'.format(AUTH_METHOD_NAME.get(status, status)))

        if status not in (AUTH_SASL_CONTINUE, AUTH_SASL_FINAL,
                          AUTH_REQUIRED_GSS_CONTINUE):
            buffer._discard_message()

    def _auth_password_message_cleartext(self):
        return _build_message(
            b'p', (self._password or '').encode(self._encoding) + b'\0')

    def _auth_password_message_md5(self, salt):
        # 'md5' + md5(md5(password + username) + salt))
        userpass = (self._password or '') + (self._user or '')
        md5_1 = hashlib.md5(userpass.encode(self._encoding)).hexdigest()
        md5_2 = hashlib.md5(md5_1.encode('ascii') + salt).hexdigest()

        return _build_message(b'p', b'md5' + md5_2.encode('ascii') + b'\0')

    def _auth_password_message_sasl_initial(self, sasl_auth_methods):
        # use the first supported advertised mechanism
        self._scram = SCRAMAuthentication(sasl_auth_methods[0])
        # this involves a call and response with the server
        return _build_message(
            b'p', self._scram.create_client_first_message(self._user or ''))

    def _auth_password_message_sasl_continue(self, server_response):
        # determine if there is a valid server response
        self._scram.parse_server_first_message(server_response)
        # this involves a call and response with the server
        return _build_message(
            b'p', self._scram.create_client_final_message(
                self._password or ''))

    def _auth_gss_init_gssapi(self):
        try:
            import gssapi
        except ModuleNotFoundError:
            raise apg_exc.InterfaceError(
                'gssapi module not found; please install asyncpg[gssauth] to '
                'use asyncpg with Kerberos/GSSAPI/SSPI authentication'
            ) from None

        service_name, host = self._auth_gss_get_service()
        self._gss_ctx = gssapi.SecurityContext(
            name=gssapi.Name(
                f'{service_name}@{host}', gssapi.NameType.hostbased_service),
            usage='initiate')

    def _auth_gss_init_sspi(self, negotiate):
        try:
            import sspilib
        except ModuleNotFoundError:
            raise apg_exc.InterfaceError(
                'sspilib module not found; please install asyncpg[gssauth] to '
                'use asyncpg with Kerberos/GSSAPI/SSPI authentication'
            ) from None

        service_name, host = self._auth_gss_get_service()
        self._gss_ctx = sspilib.ClientSecurityContext(
            target_name=f'{service_name}/{host}',
            credential=sspilib.UserCredential(
                protocol='Negotiate' if negotiate else 'Kerberos'))

    def _auth_gss_get_service(self):
        service_name = self._con_params.krbsrvname or 'postgres'
        if isinstance(self._address, str):
            raise apg_exc.InternalClientError(
                'GSSAPI/SSPI authentication is only supported for TCP/IP '
                'connections')

        return service_name, self._address[0]

    def _auth_gss_step(self, server_response):
        token = self._gss_ctx.step(server_response)
        if not token:
            self._gss_ctx = None
            return None
        return _build_message(b'p', token)

    # asyncio callbacks:

    def connection_made(self, transport):
        self._transport = transport
        self._is_ssl = transport.get_extra_info('ssl_object') is not None

        sock = transport.get_extra_info('socket')
        if (sock is not None and
              (not hasattr(socket, 'AF_UNIX')
               or sock.family != socket.AF_UNIX)):
            sock.setsockopt(socket.IPPROTO_TCP,
                            socket.TCP_NODELAY, 1)

        try:
            self._connect()
        except Exception as ex:
            transport.abort()
            self._con_status = CONNECTION_BAD
            self._set_state(PROTOCOL_FAILED)
            self._on_error(ex)

    def connection_lost(self, exc):
        self._con_status = CONNECTION_BAD
        self._set_state(PROTOCOL_FAILED)
        self._on_connection_lost(exc)

    def pause_writing(self):
        self._writing_allowed.clear()

    def resume_writing(self):
        self._writing_allowed.set()

    @property
    def is_ssl(self):
        return self._is_ssl

    @is_ssl.setter
    def is_ssl(self, value):
        self._is_ssl = bool(value)


class Timer:
    def __init__(self, budget):
        self._budget = budget
        self._started = 0

    def __enter__(self):
        if self._budget is not None:
            self._started = time.monotonic()

    def __exit__(self, et, e, tb):
        if self._budget is not None:
            self._budget -= time.monotonic() - self._started

    def get_remaining_budget(self):
        return self._budget

    def has_budget_greater_than(self, amount):
        if self._budget is None:
            # Unlimited budget.
            return True
        else:
            return self._budget > amount


class Protocol(BaseProtocol, asyncio.Protocol):
    pass
