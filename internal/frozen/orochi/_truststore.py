"""The module _macos of truststore, by Seth Michael Larson, on orochi.

truststore has macOS decide about the certificates of a server, through ctypes,
which orochi does not have. On macOS an import of truststore._macos, also of a
copy of truststore inside another package, finds this module in the place of
that file. It has the two functions that truststore imports; the calls of
Security.framework are in Go (_orochi_truststore).
"""

import _imp
import contextlib
import ssl
from importlib.machinery import ModuleSpec

from ._ssl_constants import _set_ssl_context_verify_mode

# No import finds the Go half, so that a program sees the built-in modules that it
# sees on CPython.
_go = _imp.create_builtin(ModuleSpec("_orochi_truststore", None))
_imp.exec_builtin(_go)

# The errors that a context without CERT_REQUIRED accepts, as truststore has it.
_NOT_TRUSTED = -67843  # errSecNotTrusted
_EXPIRED = -67818  # errSecCertificateExpired


@contextlib.contextmanager
def _configure_context(ctx):
    """Keep the ssl module from checking the certificates in the with block."""
    check_hostname = ctx.check_hostname
    verify_mode = ctx.verify_mode
    ctx.check_hostname = False
    _set_ssl_context_verify_mode(ctx, ssl.CERT_NONE)
    try:
        yield
    finally:
        ctx.check_hostname = check_hostname
        _set_ssl_context_verify_mode(ctx, verify_mode)


def _verify_peercerts_impl(ssl_context, cert_chain, server_hostname=None):
    """Raise SSLCertVerificationError unless macOS, with the certificates that
    were loaded into ssl_context as further anchors, trusts cert_chain, a list
    of DER, for server_hostname."""
    hostname = None
    if server_hostname is not None and ssl_context.check_hostname:
        hostname = server_hostname.encode("ascii")
    # Either of the two flags, as the bit of VERIFY_CRL_CHECK_LEAF is in both.
    revocation = bool(ssl_context.verify_flags & ssl.VERIFY_CRL_CHECK_CHAIN)
    failure = _go.evaluate(
        list(cert_chain),
        ssl_context.get_ca_certs(binary_form=True),
        hostname,
        revocation,
    )
    if failure is None:
        return
    code, message = failure
    if ssl_context.verify_mode != ssl.CERT_REQUIRED and code in (_NOT_TRUSTED, _EXPIRED):
        return
    err = ssl.SSLCertVerificationError(message)
    err.verify_message = message
    err.verify_code = code
    raise err
