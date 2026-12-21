//go:build windows && !orochi_nossl

// The Windows-only functions of _ssl: enum_certificates and enum_crls, a
// translation of the `#ifdef _MSC_VER` block of Modules/_ssl.c of CPython
// 3.15.3 (certEncodingType, parseKeyUsage, ssl_collect_certificates,
// _ssl_enum_certificates_impl and _ssl_enum_crls_impl) onto the crypt32 API.
//
// orochi: golang.org/x/sys/windows has the certificate store calls that
// enum_certificates needs, but not CertEnumCRLsInStore, CertFreeCRLContext,
// CertGetEnhancedKeyUsage and CertAddStoreToCollection; those are called
// through crypt32.dll here. The functions cannot be tested away from a
// Windows host: this file is only built and vetted for GOOS=windows.

package vm

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	sslCrypt32                   = windows.NewLazySystemDLL("crypt32.dll")
	sslProcCertEnumCRLsInStore   = sslCrypt32.NewProc("CertEnumCRLsInStore")
	sslProcCertFreeCRLContext    = sslCrypt32.NewProc("CertFreeCRLContext")
	sslProcCertGetEnhancedKeyUse = sslCrypt32.NewProc("CertGetEnhancedKeyUsage")
	sslProcCertAddStoreToColl    = sslCrypt32.NewProc("CertAddStoreToCollection")
)

const sslCertPhysicalStoreAddEnableFlag = 0x1 // CERT_PHYSICAL_STORE_ADD_ENABLE_FLAG

// sslCRLContext is CRL_CONTEXT.
type sslCRLContext struct {
	EncodingType uint32
	EncodedCRL   *byte
	Length       uint32
	CRLInfo      uintptr
	Store        windows.Handle
}

// sslPlatformMethods are the methods of the module that only exist on
// Windows (_SSL_ENUM_CERTIFICATES_METHODDEF and _SSL_ENUM_CRLS_METHODDEF).
func sslPlatformMethods() []PyMethodDef {
	return []PyMethodDef{
		{MlName: "enum_certificates", MlMeth: methFastcallKw(_ssl_enum_certificates), MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlDoc: "enum_certificates($module, /, store_name)\n--\n\n" +
				"Retrieve certificates from Windows' cert store.\n\n" +
				"store_name may be one of 'CA', 'ROOT' or 'MY'.  The system may\n" +
				"provide more cert storages, too.  The function returns a list of\n" +
				"(bytes, encoding_type, trust) tuples.  The encoding_type flag can be\n" +
				"interpreted with X509_ASN_ENCODING or PKCS_7_ASN_ENCODING.  The\n" +
				"trust setting is either a set of OIDs or the boolean True."},
		{MlName: "enum_crls", MlMeth: methFastcallKw(_ssl_enum_crls), MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlDoc: "enum_crls($module, /, store_name)\n--\n\n" +
				"Retrieve CRLs from Windows' cert store.\n\n" +
				"store_name may be one of 'CA', 'ROOT' or 'MY'.  The system may provide\n" +
				"more cert storages, too.  The function returns a list of (bytes,\n" +
				"encoding_type) tuples.  The encoding_type flag can be interpreted with\n" +
				"X509_ASN_ENCODING or PKCS_7_ASN_ENCODING."},
	}
}

var (
	_ssl_enum_certificates_parser = _PyArg_Parser{keywords: []string{"store_name"}, fname: "enum_certificates"}
	_ssl_enum_crls_parser         = _PyArg_Parser{keywords: []string{"store_name"}, fname: "enum_crls"}
)

// _ssl_enum_certificates is the clinic wrapper of enum_certificates
// (store_name: str).
func _ssl_enum_certificates(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl_enum_certificates_parser, 1, 1, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	storeName, ok := sslClinicStr(ts, "enum_certificates", "argument 'store_name'", unpacked[0])
	if !ok {
		return NULL
	}
	return _ssl_enum_certificates_impl(ts, module, storeName)
}

// _ssl_enum_crls is the clinic wrapper of enum_crls (store_name: str).
func _ssl_enum_crls(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl_enum_crls_parser, 1, 1, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	storeName, ok := sslClinicStr(ts, "enum_crls", "argument 'store_name'", unpacked[0])
	if !ok {
		return NULL
	}
	return _ssl_enum_crls_impl(ts, module, storeName)
}

// sslSetFromWindowsErr is PyErr_SetFromWindowsErr(0) for the error that a
// call of the Windows API returned (time_SetFromWindowsErr builds the
// OSError the same way).
func sslSetFromWindowsErr(ts *ThreadState, err error) Value {
	time_SetFromWindowsErr(ts, err)
	return NULL
}

// certEncodingType is certEncodingType: "x509_asn" or "pkcs_7_asn" for the
// two encodings, else the number.
func certEncodingType(ts *ThreadState, encodingType uint32) Value {
	switch encodingType {
	case windows.X509_ASN_ENCODING:
		return PyUnicode_InternFromString(ts, "x509_asn").value()
	case windows.PKCS_7_ASN_ENCODING:
		return PyUnicode_InternFromString(ts, "pkcs_7_asn").value()
	default:
		return MakeInt(int64(encodingType))
	}
}

// parseKeyUsage is parseKeyUsage: the enhanced key usage of a certificate
// (CertGetEnhancedKeyUsage with flags) as a frozenset of OIDs, or True when
// the certificate has no such property or extension.
func parseKeyUsage(ts *ThreadState, certCtx *windows.CertContext, flags uint32) Value {
	var size uint32
	r, _, e := sslProcCertGetEnhancedKeyUse.Call(uintptr(unsafe.Pointer(certCtx)), uintptr(flags), 0,
		uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		if e == syscall.Errno(windows.CRYPT_E_NOT_FOUND) {
			return Py_True
		}
		return sslSetFromWindowsErr(ts, e)
	}
	// 8-byte units keep the CERT_ENHKEY_USAGE and its pointers aligned
	usageBuf := make([]uint64, (size+7)/8+1)
	usage := (*windows.CertEnhKeyUsage)(unsafe.Pointer(&usageBuf[0]))
	// Now get the actual enhanced usage property
	r, _, e = sslProcCertGetEnhancedKeyUse.Call(uintptr(unsafe.Pointer(certCtx)), uintptr(flags),
		uintptr(unsafe.Pointer(usage)), uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		if e == syscall.Errno(windows.CRYPT_E_NOT_FOUND) {
			return Py_True
		}
		return sslSetFromWindowsErr(ts, e)
	}
	retval := PyFrozenSet_New(ts, NULL)
	if retval.IsNULL() {
		return NULL
	}
	if usage.Length != 0 {
		for _, id := range unsafe.Slice(usage.UsageIdentifiers, usage.Length) {
			if id == nil {
				continue
			}
			oid := PyUnicode_FromString(windows.BytePtrToString(id))
			if oid.IsNULL() || PySet_Add(ts, retval, oid) == -1 {
				return NULL
			}
		}
	}
	runtime.KeepAlive(usageBuf)
	return retval
}

// ssl_collect_certificates collects the system certificate stores listed in
// system_stores into a collection certificate store for being enumerated. The
// store must be readable to be added to the store collection. It returns 0
// and the error when no store could be added.
func ssl_collect_certificates(storeName string) (windows.Handle, error) {
	systemStores := []uint32{
		windows.CERT_SYSTEM_STORE_LOCAL_MACHINE,
		windows.CERT_SYSTEM_STORE_LOCAL_MACHINE_ENTERPRISE,
		windows.CERT_SYSTEM_STORE_LOCAL_MACHINE_GROUP_POLICY,
		windows.CERT_SYSTEM_STORE_CURRENT_USER,
		windows.CERT_SYSTEM_STORE_CURRENT_USER_GROUP_POLICY,
		windows.CERT_SYSTEM_STORE_SERVICES,
		windows.CERT_SYSTEM_STORE_USERS,
	}
	hCollectionStore, err := windows.CertOpenStore(windows.CERT_STORE_PROV_COLLECTION, 0, 0, 0, 0)
	if err != nil {
		return 0, err
	}
	// CERT_STORE_PROV_SYSTEM_A takes the name as a NUL-terminated ANSI string
	name := append([]byte(storeName), 0)
	storesAdded := 0
	var lastErr error
	for _, systemStore := range systemStores {
		hSystemStore, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM_A, 0, 0,
			windows.CERT_STORE_READONLY_FLAG|systemStore, uintptr(unsafe.Pointer(&name[0])))
		if err != nil {
			lastErr = err
			continue
		}
		r, _, e := sslProcCertAddStoreToColl.Call(uintptr(hCollectionStore), uintptr(hSystemStore),
			sslCertPhysicalStoreAddEnableFlag, 0)
		if r != 0 {
			storesAdded++
		} else {
			lastErr = e
		}
		windows.CertCloseStore(hSystemStore, 0) // flag must be 0
	}
	runtime.KeepAlive(name)
	if storesAdded == 0 {
		windows.CertCloseStore(hCollectionStore, windows.CERT_CLOSE_STORE_FORCE_FLAG)
		return 0, lastErr
	}
	return hCollectionStore, nil
}

// _ssl_enum_certificates_impl returns the list of the (bytes, encoding_type,
// trust) tuples of the certificates of the store storeName.
func _ssl_enum_certificates_impl(ts *ThreadState, module Value, storeName string) Value {
	result := PySet_New(ts, NULL)
	if result.IsNULL() {
		return NULL
	}
	hCollectionStore, err := ssl_collect_certificates(storeName)
	if hCollectionStore == 0 {
		return sslSetFromWindowsErr(ts, err)
	}

	var certCtx *windows.CertContext
	for {
		// the enumeration frees the previous context itself
		certCtx, _ = windows.CertEnumCertificatesInStore(hCollectionStore, certCtx)
		if certCtx == nil {
			break
		}
		cert := PyBytes_FromStringAndSize(string(unsafe.Slice(certCtx.EncodedCert, certCtx.Length)))
		if cert.IsNULL() {
			result = NULL
			break
		}
		enc := certEncodingType(ts, certCtx.EncodingType)
		if enc.IsNULL() {
			result = NULL
			break
		}
		keyusage := parseKeyUsage(ts, certCtx, windows.CERT_FIND_PROP_ONLY_ENHKEY_USAGE_FLAG)
		if Is(keyusage, Py_True) {
			keyusage = parseKeyUsage(ts, certCtx, windows.CERT_FIND_EXT_ONLY_ENHKEY_USAGE_FLAG)
		}
		if keyusage.IsNULL() {
			result = NULL
			break
		}
		tup := PyTuple_Pack(cert, enc, keyusage)
		if PySet_Add(ts, result, tup) == -1 {
			result = NULL
			break
		}
	}
	if certCtx != nil {
		// loop ended with an error, need to clean up context manually
		windows.CertFreeCertificateContext(certCtx)
	}

	// CERT_CLOSE_STORE_FORCE_FLAG forces freeing of memory for all contexts
	// associated with the store, in this case our collection store and the
	// associated system stores.
	if err := windows.CertCloseStore(hCollectionStore, windows.CERT_CLOSE_STORE_FORCE_FLAG); err != nil {
		// This error case might shadow another exception.
		return sslSetFromWindowsErr(ts, err)
	}

	// convert set to list
	if result.IsNULL() {
		return NULL
	}
	return PySequence_List(ts, result)
}

// _ssl_enum_crls_impl returns the list of the (bytes, encoding_type) tuples
// of the CRLs of the store storeName.
func _ssl_enum_crls_impl(ts *ThreadState, module Value, storeName string) Value {
	result := PySet_New(ts, NULL)
	if result.IsNULL() {
		return NULL
	}
	hCollectionStore, err := ssl_collect_certificates(storeName)
	if hCollectionStore == 0 {
		return sslSetFromWindowsErr(ts, err)
	}

	var crlCtx *sslCRLContext
	for {
		// the enumeration frees the previous context itself
		r, _, _ := sslProcCertEnumCRLsInStore.Call(uintptr(hCollectionStore), uintptr(unsafe.Pointer(crlCtx)))
		// the context belongs to crypt32, not to Go's heap (vet cannot see
		// that in a conversion of the uintptr)
		crlCtx = *(**sslCRLContext)(unsafe.Pointer(&r))
		if crlCtx == nil {
			break
		}
		crl := PyBytes_FromStringAndSize(string(unsafe.Slice(crlCtx.EncodedCRL, crlCtx.Length)))
		if crl.IsNULL() {
			result = NULL
			break
		}
		enc := certEncodingType(ts, crlCtx.EncodingType)
		if enc.IsNULL() {
			result = NULL
			break
		}
		tup := PyTuple_Pack(crl, enc)
		if PySet_Add(ts, result, tup) == -1 {
			result = NULL
			break
		}
	}
	if crlCtx != nil {
		// loop ended with an error, need to clean up context manually
		sslProcCertFreeCRLContext.Call(uintptr(unsafe.Pointer(crlCtx)))
	}

	// CERT_CLOSE_STORE_FORCE_FLAG forces freeing of memory for all contexts
	// associated with the store, in this case our collection store and the
	// associated system stores.
	if err := windows.CertCloseStore(hCollectionStore, windows.CERT_CLOSE_STORE_FORCE_FLAG); err != nil {
		// This error case might shadow another exception.
		return sslSetFromWindowsErr(ts, err)
	}

	// convert set to list
	if result.IsNULL() {
		return NULL
	}
	return PySequence_List(ts, result)
}
