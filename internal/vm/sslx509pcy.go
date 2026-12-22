//go:build !orochi_nossl

// This file is a translation to Go, with changes, of parts of these files of
// OpenSSL 3.6:
//   crypto/x509/pcy_cache.c
//     Copyright 2004-2026 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/pcy_data.c
//     Copyright 2004-2021 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/pcy_local.h
//     Copyright 2004-2023 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/pcy_map.c
//     Copyright 2004-2021 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/pcy_node.c
//     Copyright 2004-2023 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/pcy_tree.c
//     Copyright 2004-2026 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/v3_cpols.c
//   crypto/x509/v3_int.c
//   crypto/x509/v3_pcons.c
//   crypto/x509/v3_pmaps.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// A port of OpenSSL 3.6's certificate policy checking
// (crypto/x509/pcy_cache.c: policy_cache_create, policy_cache_new,
// ossl_policy_cache_set, ossl_policy_cache_find_data, policy_cache_set_int;
// crypto/x509/pcy_data.c: ossl_policy_data_new; crypto/x509/pcy_map.c:
// ossl_policy_cache_set_mapping; crypto/x509/pcy_node.c:
// ossl_policy_level_find_node, ossl_policy_tree_find_sk,
// ossl_policy_level_add_node, ossl_policy_node_match;
// crypto/x509/pcy_tree.c: tree_init, tree_link_matching_nodes,
// tree_link_nodes, tree_add_unmatched, tree_link_unmatched, tree_link_any,
// tree_prune, tree_add_auth_node, tree_calculate_authority_set,
// tree_calculate_user_set, tree_evaluate and X509_policy_check), with the
// d2i templates of the extensions it reads (CERTIFICATEPOLICIES,
// POLICYINFO, POLICYQUALINFO, USERNOTICE, NOTICEREF, DISPLAYTEXT,
// POLICY_CONSTRAINTS, POLICY_MAPPINGS and the inhibitAnyPolicy INTEGER of
// crypto/x509/v3_cpols.c, v3_pcons.c, v3_pmaps.c and v3_int.c).
// check_policy of x509_vfy.c, which calls X509_policy_check, is in
// sslx509vfy.go.
//
// orochi: how this differs from OpenSSL:
//   - The extensions are read as certificates are (sslx509.go): lengths
//     must be definite.
//   - The policy qualifiers are decoded by their templates but not kept:
//     nothing in _ssl reads them (they only reach the X509_POLICY_NODE
//     accessors and the tree trace printing, which are not ported).
//   - The tree is not returned: _ssl never asks for it
//     (X509_STORE_CTX_get0_policy_tree), and the user policy set is always
//     empty because _ssl sets no policies in the X509_VERIFY_PARAM.
//   - A certificate's policy cache is filled under the store's lock that
//     sslVerifyPeerChain holds for the whole verification, where OpenSSL
//     takes the certificate's own lock.

package vm

import (
	"bytes"
	"sort"
)

// The return values of X509_policy_check and tree_init
// (include/openssl/x509_vfy.h.in).
const (
	x509PcyTreeFailure  = -2 /* Failure to satisfy explicit policy */
	x509PcyTreeInvalid  = -1 /* Inconsistent or invalid extensions */
	x509PcyTreeInternal = 0  /* Internal error, most likely malloc */
	x509PcyTreeValid    = 1  /* Success */
	x509PcyTreeEmpty    = 2  /* tree_init only: empty tree */
	x509PcyTreeExplicit = 4  /* tree_init only: explicit policy required */
)

// The X509_POLICY_DATA flags of pcy_local.h.
const (
	policyDataFlagMapped           = 0x1
	policyDataFlagMappedAny        = 0x2
	policyDataFlagMapMask          = 0x3
	policyDataFlagSharedQualifiers = 0x4
	policyDataFlagExtraNode        = 0x8
	policyDataFlagCritical         = 0x10
	policyFlagAnyPolicy            = 0x2
	opensslPolicyTreeNodesMax      = 1000
	sslOIDContentAnyPolicy         = "\x55\x1d\x20\x00" // 2.5.29.32.0
	sslOIDQualifierCPS             = "1.3.6.1.5.5.7.2.1"
	sslOIDQualifierUserNotice      = "1.3.6.1.5.5.7.2.2"
)

// sslPolicyData is X509_POLICY_DATA; the OIDs are the content octets of
// the OBJECT IDENTIFIER.
type sslPolicyData struct {
	flags             uint32
	validPolicy       []byte
	expectedPolicySet [][]byte
}

// sslPolicyCache is X509_POLICY_CACHE. data nil is a NULL stack.
type sslPolicyCache struct {
	anyPolicy    *sslPolicyData
	data         []*sslPolicyData
	hasData      bool
	anySkip      int64
	explicitSkip int64
	mapSkip      int64
}

// sslPolicyNode is X509_POLICY_NODE.
type sslPolicyNode struct {
	data   *sslPolicyData
	parent *sslPolicyNode
	nchild int
}

// sslPolicyLevel is X509_POLICY_LEVEL.
type sslPolicyLevel struct {
	cert      *sslX509
	nodes     []*sslPolicyNode
	anyPolicy *sslPolicyNode
	flags     uint32
}

// sslPolicyTree is X509_POLICY_TREE.
type sslPolicyTree struct {
	nodeCount    int
	nodeMaximum  int
	levels       []sslPolicyLevel
	authPolicies []*sslPolicyNode
	userPolicies []*sslPolicyNode
	flags        uint32
}

// sslOBJCmp is OBJ_cmp on the content octets.
func sslOBJCmp(a, b []byte) int {
	if d := len(a) - len(b); d != 0 {
		return d
	}
	return bytes.Compare(a, b)
}

func sslIsAnyPolicy(oid []byte) bool {
	return string(oid) == sslOIDContentAnyPolicy
}

// --- the extension templates ---

// sslD2iOIDNode decodes an ASN1_OBJECT element: its content octets and
// its text.
func sslD2iOIDNode(n *sslDERNode) ([]byte, string, bool) {
	if !sslIsUniversal(n, sslV_ASN1_OBJECT) {
		return nil, "", false
	}
	s, content, ok := sslD2iASN1Object(n)
	if !ok {
		return nil, "", false
	}
	return content, s, true
}

// sslD2iDisplayText decodes a DISPLAYTEXT, an MSTRING of IA5String,
// VisibleString, BMPString or UTF8String.
func sslD2iDisplayText(n *sslDERNode) bool {
	_, ok := sslD2iASN1MString(n, sslB_ASN1_DISPLAYTEXT)
	return ok
}

// sslD2iNoticeRef decodes a NOTICEREF: SEQUENCE { organization
// DISPLAYTEXT, noticenos SEQUENCE OF INTEGER }, whose tag the caller has
// matched.
func sslD2iNoticeRef(n *sslDERNode) bool {
	if !n.constructed {
		return false // ASN1_R_SEQUENCE_NOT_CONSTRUCTED
	}
	ref, err := sslDERChildren(n.content)
	if err != nil || len(ref) != 2 || !sslD2iDisplayText(ref[0]) {
		return false
	}
	/* The form of a SEQUENCE OF is not checked. */
	if !sslIsUniversal(ref[1], sslV_ASN1_SEQUENCE) {
		return false
	}
	nos, err := sslDERChildren(ref[1].content)
	if err != nil {
		return false
	}
	for _, no := range nos {
		if !sslIsUniversal(no, sslV_ASN1_INTEGER) {
			return false
		}
		if _, ok := sslD2iASN1Integer(no, sslV_ASN1_INTEGER); !ok {
			return false
		}
	}
	return true
}

// sslD2iUserNotice decodes a USERNOTICE: SEQUENCE { noticeref NOTICEREF
// OPTIONAL, exptext DISPLAYTEXT OPTIONAL }. As the last field of the
// SEQUENCE, exptext must decode when octets remain.
func sslD2iUserNotice(n *sslDERNode) bool {
	if !sslIsUniversal(n, sslV_ASN1_SEQUENCE) || !n.constructed {
		return false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return false
	}
	i := 0
	if i < len(parts) && sslIsUniversal(parts[i], sslV_ASN1_SEQUENCE) {
		if !sslD2iNoticeRef(parts[i]) {
			return false
		}
		i++
	}
	if i < len(parts) {
		if !sslD2iDisplayText(parts[i]) {
			return false
		}
		i++
	}
	return i == len(parts)
}

// sslD2iPolicyQualInfo decodes a POLICYQUALINFO: SEQUENCE { pqualid
// OBJECT IDENTIFIER, d ADB by pqualid: IA5String for id-qt-cps,
// USERNOTICE for id-qt-unotice, else ANY }.
func sslD2iPolicyQualInfo(qual *sslDERNode) bool {
	if !sslIsUniversal(qual, sslV_ASN1_SEQUENCE) || !qual.constructed {
		return false
	}
	qp, err := sslDERChildren(qual.content)
	if err != nil || len(qp) != 2 {
		return false
	}
	_, qid, ok := sslD2iOIDNode(qp[0])
	if !ok {
		return false
	}
	switch qid {
	case sslOIDQualifierCPS:
		if !sslIsUniversal(qp[1], vASN1IA5String) {
			return false
		}
		_, ok = sslD2iASN1Primitive(qp[1], vASN1IA5String)
	case sslOIDQualifierUserNotice:
		ok = sslD2iUserNotice(qp[1])
	default:
		_, ok = sslD2iASN1Any(qp[1])
	}
	return ok
}

// sslPolicyInfo is POLICYINFO without its qualifiers.
type sslPolicyInfo struct {
	policyid []byte
}

// sslD2iCertificatePolicies is d2i_CERTIFICATEPOLICIES: SEQUENCE OF
// POLICYINFO, POLICYINFO being SEQUENCE { policyid OBJECT IDENTIFIER,
// qualifiers SEQUENCE OF POLICYQUALINFO OPTIONAL }. The form of a
// SEQUENCE OF is not checked.
func sslD2iCertificatePolicies(value []byte) ([]sslPolicyInfo, bool) {
	n, ok := sslExtTop(value)
	if !ok || !sslIsUniversal(n, sslV_ASN1_SEQUENCE) {
		return nil, false
	}
	infos, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	out := make([]sslPolicyInfo, 0, len(infos))
	for _, info := range infos {
		if !sslIsUniversal(info, sslV_ASN1_SEQUENCE) || !info.constructed {
			return nil, false
		}
		parts, err := sslDERChildren(info.content)
		if err != nil || len(parts) < 1 || len(parts) > 2 {
			return nil, false
		}
		id, _, ok := sslD2iOIDNode(parts[0])
		if !ok {
			return nil, false
		}
		if len(parts) == 2 {
			q := parts[1]
			if !sslIsUniversal(q, sslV_ASN1_SEQUENCE) {
				return nil, false
			}
			quals, err := sslDERChildren(q.content)
			if err != nil {
				return nil, false
			}
			for _, qual := range quals {
				if !sslD2iPolicyQualInfo(qual) {
					return nil, false
				}
			}
		}
		out = append(out, sslPolicyInfo{policyid: id})
	}
	return out, true
}

// sslPolicyConstraints is POLICY_CONSTRAINTS.
type sslPolicyConstraints struct {
	requireExplicitPolicy *sslASN1Integer
	inhibitPolicyMapping  *sslASN1Integer
}

// sslD2iPolicyConstraints is d2i_POLICY_CONSTRAINTS: SEQUENCE {
// requireExplicitPolicy [0] IMPLICIT INTEGER OPTIONAL,
// inhibitPolicyMapping [1] IMPLICIT INTEGER OPTIONAL }.
func sslD2iPolicyConstraints(value []byte) (*sslPolicyConstraints, bool) {
	n, ok := sslExtTop(value)
	if !ok || !sslIsUniversal(n, sslV_ASN1_SEQUENCE) || !n.constructed {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	pc := &sslPolicyConstraints{}
	i := 0
	for _, tag := range []int{0, 1} {
		if i < len(parts) && parts[i].class == 2 && parts[i].tag == tag {
			v, ok := sslD2iASN1Integer(parts[i], sslV_ASN1_INTEGER)
			if !ok {
				return nil, false
			}
			if tag == 0 {
				pc.requireExplicitPolicy = &v
			} else {
				pc.inhibitPolicyMapping = &v
			}
			i++
		}
	}
	if i != len(parts) {
		return nil, false
	}
	return pc, true
}

// sslPolicyMapping is POLICY_MAPPING.
type sslPolicyMapping struct {
	issuerDomainPolicy  []byte
	subjectDomainPolicy []byte
}

// sslD2iPolicyMappings is d2i_POLICY_MAPPINGS: SEQUENCE OF SEQUENCE {
// issuerDomainPolicy OBJECT IDENTIFIER, subjectDomainPolicy OBJECT
// IDENTIFIER }. The form of the SEQUENCE OF is not checked.
func sslD2iPolicyMappings(value []byte) ([]sslPolicyMapping, bool) {
	n, ok := sslExtTop(value)
	if !ok || !sslIsUniversal(n, sslV_ASN1_SEQUENCE) {
		return nil, false
	}
	maps, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	out := make([]sslPolicyMapping, 0, len(maps))
	for _, m := range maps {
		if !sslIsUniversal(m, sslV_ASN1_SEQUENCE) || !m.constructed {
			return nil, false
		}
		parts, err := sslDERChildren(m.content)
		if err != nil || len(parts) != 2 {
			return nil, false
		}
		idp, _, ok1 := sslD2iOIDNode(parts[0])
		sdp, _, ok2 := sslD2iOIDNode(parts[1])
		if !ok1 || !ok2 {
			return nil, false
		}
		out = append(out, sslPolicyMapping{idp, sdp})
	}
	return out, true
}

// sslD2iASN1IntegerExt is d2i_ASN1_INTEGER (the inhibitAnyPolicy value).
func sslD2iASN1IntegerExt(value []byte) (*sslASN1Integer, bool) {
	n, ok := sslExtTop(value)
	if !ok || !sslIsUniversal(n, sslV_ASN1_INTEGER) {
		return nil, false
	}
	v, ok := sslD2iASN1Integer(n, sslV_ASN1_INTEGER)
	if !ok {
		return nil, false
	}
	return &v, true
}

// --- pcy_data.c, pcy_cache.c, pcy_map.c ---

// sslPolicyDataNew is ossl_policy_data_new: data for a policy, or with the
// id cid when it is not nil.
func sslPolicyDataNew(policy *sslPolicyInfo, cid []byte, crit bool) *sslPolicyData {
	if policy == nil && cid == nil {
		return nil
	}
	ret := &sslPolicyData{expectedPolicySet: [][]byte{}}
	if crit {
		ret.flags = policyDataFlagCritical
	}
	if cid != nil {
		ret.validPolicy = cid
	} else {
		ret.validPolicy = policy.policyid
	}
	return ret
}

// sslPolicyCacheCreate is policy_cache_create.
func sslPolicyCacheCreate(x *sslX509, policies []sslPolicyInfo, crit bool) int {
	cache := x.policyCache
	ret := 0
	num := len(policies)
	if num <= 0 {
		goto badPolicy
	}
	cache.data = []*sslPolicyData{}
	cache.hasData = true
	for i := 0; i < num; i++ {
		data := sslPolicyDataNew(&policies[i], nil, crit)
		/*
		 * Duplicate policy OIDs are illegal: reject if matches found.
		 */
		if sslIsAnyPolicy(data.validPolicy) {
			if cache.anyPolicy != nil {
				ret = -1
				goto badPolicy
			}
			cache.anyPolicy = data
		} else if sslPolicyCacheFindData(cache, data.validPolicy) != nil {
			ret = -1
			goto badPolicy
		} else {
			cache.data = append(cache.data, data)
		}
	}
	/* Sort so we can find more quickly */
	sslPolicyDataSort(cache.data)
	ret = 1

badPolicy:
	if ret == -1 {
		x.exFlags |= exflagINVALIDPOLICY
	}
	if ret <= 0 {
		cache.data = nil
		cache.hasData = false
	}
	return ret
}

func sslPolicyDataSort(d []*sslPolicyData) {
	sort.SliceStable(d, func(i, j int) bool { return sslOBJCmp(d[i].validPolicy, d[j].validPolicy) < 0 })
}

// sslPolicyCacheNew is policy_cache_new.
func sslPolicyCacheNew(x *sslX509) int {
	if x.policyCache != nil {
		return 1
	}
	cache := &sslPolicyCache{anySkip: -1, explicitSkip: -1, mapSkip: -1}
	x.policyCache = cache

	/*
	 * Handle requireExplicitPolicy *first*. Need to process this even if we
	 * don't have any policies.
	 */
	var pcons *sslPolicyConstraints
	if ext, i := sslX509GetExt(x.exts, oidPolicyConstraints); ext != nil {
		var ok bool
		if pcons, ok = sslD2iPolicyConstraints(ext.value); !ok {
			goto badCache
		}
	} else if i != -1 {
		goto badCache
	}
	if pcons != nil {
		if pcons.requireExplicitPolicy == nil && pcons.inhibitPolicyMapping == nil {
			goto badCache
		}
		if !sslPolicyCacheSetInt(&cache.explicitSkip, pcons.requireExplicitPolicy) {
			goto badCache
		}
		if !sslPolicyCacheSetInt(&cache.mapSkip, pcons.inhibitPolicyMapping) {
			goto badCache
		}
	}

	/* Process CertificatePolicies */
	{
		ext, i := sslX509GetExt(x.exts, oidCertPolicies)
		var cpols []sslPolicyInfo
		ok := false
		if ext != nil {
			cpols, ok = sslD2iCertificatePolicies(ext.value)
		}
		/*
		 * If no CertificatePolicies extension or problem decoding then there
		 * is no point continuing because the valid policies will be NULL.
		 */
		if !ok {
			/* If not absent some problem with extension */
			if i != -1 {
				goto badCache
			}
			return 1
		}
		if r := sslPolicyCacheCreate(x, cpols, i == 1); r <= 0 {
			return r
		}
	}

	if ext, i := sslX509GetExt(x.exts, oidPolicyMappings); ext != nil {
		maps, ok := sslD2iPolicyMappings(ext.value)
		if !ok {
			goto badCache
		}
		if sslPolicyCacheSetMapping(x, maps) <= 0 {
			goto badCache
		}
	} else if i != -1 {
		goto badCache
	}

	if ext, i := sslX509GetExt(x.exts, oidInhibitAnyPolicy); ext != nil {
		v, ok := sslD2iASN1IntegerExt(ext.value)
		if !ok || !sslPolicyCacheSetInt(&cache.anySkip, v) {
			goto badCache
		}
	} else if i != -1 {
		goto badCache
	}
	return 1

badCache:
	x.exFlags |= exflagINVALIDPOLICY
	return 1
}

// sslPolicyCacheSet is ossl_policy_cache_set.
func sslPolicyCacheSet(x *sslX509) *sslPolicyCache {
	if x.policyCache == nil {
		sslPolicyCacheNew(x)
	}
	return x.policyCache
}

// sslPolicyCacheFindData is ossl_policy_cache_find_data.
func sslPolicyCacheFindData(cache *sslPolicyCache, id []byte) *sslPolicyData {
	for _, d := range cache.data {
		if sslOBJCmp(d.validPolicy, id) == 0 {
			return d
		}
	}
	return nil
}

// sslPolicyCacheSetInt is policy_cache_set_int.
func sslPolicyCacheSetInt(out *int64, value *sslASN1Integer) bool {
	if value == nil {
		return true
	}
	if value.typ&sslV_ASN1_NEG != 0 {
		return false
	}
	*out = sslASN1IntegerGet(*value)
	return true
}

// sslPolicyCacheSetMapping is ossl_policy_cache_set_mapping.
func sslPolicyCacheSetMapping(x *sslX509, maps []sslPolicyMapping) int {
	cache := x.policyCache
	if len(maps) == 0 {
		return -1
	}
	for _, m := range maps {
		/* Reject if map to or from anyPolicy */
		if sslIsAnyPolicy(m.subjectDomainPolicy) || sslIsAnyPolicy(m.issuerDomainPolicy) {
			return -1
		}

		/* Attempt to find matching policy data */
		data := sslPolicyCacheFindData(cache, m.issuerDomainPolicy)
		/* If we don't have anyPolicy can't map */
		if data == nil && cache.anyPolicy == nil {
			continue
		}

		/* Create a NODE from anyPolicy */
		if data == nil {
			data = sslPolicyDataNew(nil, m.issuerDomainPolicy, cache.anyPolicy.flags&policyDataFlagCritical != 0)
			data.flags |= policyDataFlagMappedAny
			data.flags |= policyDataFlagSharedQualifiers
			cache.data = append(cache.data, data)
		} else {
			data.flags |= policyDataFlagMapped
		}
		data.expectedPolicySet = append(data.expectedPolicySet, m.subjectDomainPolicy)
	}
	return 1
}

// --- pcy_node.c ---

// sslPolicyTreeFindSk is ossl_policy_tree_find_sk.
func sslPolicyTreeFindSk(nodes []*sslPolicyNode, id []byte) *sslPolicyNode {
	for _, n := range nodes {
		if sslOBJCmp(n.data.validPolicy, id) == 0 {
			return n
		}
	}
	return nil
}

// sslPolicyLevelFindNode is ossl_policy_level_find_node.
func sslPolicyLevelFindNode(level *sslPolicyLevel, parent *sslPolicyNode, id []byte) *sslPolicyNode {
	for _, node := range level.nodes {
		if node.parent == parent {
			if sslOBJCmp(node.data.validPolicy, id) == 0 {
				return node
			}
		}
	}
	return nil
}

// sslPolicyLevelAddNode is ossl_policy_level_add_node. The extra_data
// argument only decides who frees data in C.
func sslPolicyLevelAddNode(level *sslPolicyLevel, data *sslPolicyData, parent *sslPolicyNode, tree *sslPolicyTree) *sslPolicyNode {
	/* Verify that the tree isn't too large.  This mitigates CVE-2023-0464 */
	if tree.nodeMaximum > 0 && tree.nodeCount >= tree.nodeMaximum {
		return nil
	}
	node := &sslPolicyNode{data: data, parent: parent}
	if level != nil {
		if sslIsAnyPolicy(data.validPolicy) {
			if level.anyPolicy != nil {
				return nil
			}
			level.anyPolicy = node
		} else {
			level.nodes = append(level.nodes, node)
		}
	}
	tree.nodeCount++
	if parent != nil {
		parent.nchild++
	}
	return node
}

// sslPolicyNodeMatch is ossl_policy_node_match.
func sslPolicyNodeMatch(lvl *sslPolicyLevel, node *sslPolicyNode, oid []byte) bool {
	x := node.data
	if lvl.flags&X509_V_FLAG_INHIBIT_MAP != 0 || x.flags&policyDataFlagMapMask == 0 {
		return sslOBJCmp(x.validPolicy, oid) == 0
	}
	for _, policyOID := range x.expectedPolicySet {
		if sslOBJCmp(policyOID, oid) == 0 {
			return true
		}
	}
	return false
}

// --- pcy_tree.c ---

// sslPolicyTreeInit is tree_init.
func sslPolicyTreeInit(certs []*sslX509, flags uint64) (*sslPolicyTree, int) {
	ret := x509PcyTreeValid
	n := len(certs) - 1 /* RFC5280 paths omit the TA */
	explicitPolicy := n + 1
	if flags&X509_V_FLAG_EXPLICIT_POLICY != 0 {
		explicitPolicy = 0
	}
	anySkip := n + 1
	if flags&X509_V_FLAG_INHIBIT_ANY != 0 {
		anySkip = 0
	}
	mapSkip := n + 1
	if flags&X509_V_FLAG_INHIBIT_MAP != 0 {
		mapSkip = 0
	}

	if n < 0 {
		return nil, x509PcyTreeInternal
	}
	/* Can't do anything with just a trust anchor */
	if n == 0 {
		return nil, x509PcyTreeEmpty
	}

	/*
	 * First setup the policy cache in all n non-TA certificates, this will be
	 * used in X509_verify_cert() which will invoke the verify callback for all
	 * certificates with invalid policy extensions.
	 */
	for i := n - 1; i >= 0; i-- {
		/* Call for side-effect of computing hash and caching extensions */
		certs[i].cacheExtensions()
		sslPolicyCacheSet(certs[i])
	}

	/*
	 * At this point check for invalid policies and required explicit policy.
	 * Note that the explicit_policy counter is a count-down to zero, with the
	 * requirement kicking in if and once it does that.  The counter is
	 * decremented for every non-self-issued certificate in the path, but may
	 * be further reduced by policy constraints in a non-leaf certificate.
	 *
	 * The ultimate policy set is the intersection of all the policies along
	 * the path, if we hit a certificate with an empty policy set, and explicit
	 * policy is required we're done.
	 */
	for i := n - 1; i >= 0 && (explicitPolicy > 0 || ret&x509PcyTreeEmpty == 0); i-- {
		x := certs[i]
		exFlags := x.exFlags

		/* All the policies are already cached, we can return early */
		if exFlags&exflagINVALIDPOLICY != 0 {
			return nil, x509PcyTreeInvalid
		}

		/* Access the cache which we now know exists */
		cache := sslPolicyCacheSet(x)

		if ret&x509PcyTreeValid != 0 && !cache.hasData {
			ret = x509PcyTreeEmpty
		}
		if explicitPolicy > 0 {
			if exFlags&exflagSI == 0 {
				explicitPolicy--
			}
			if cache.explicitSkip >= 0 && cache.explicitSkip < int64(explicitPolicy) {
				explicitPolicy = int(cache.explicitSkip)
			}
		}
	}

	if explicitPolicy == 0 {
		ret |= x509PcyTreeExplicit
	}
	if ret&x509PcyTreeValid == 0 {
		return nil, ret
	}

	/* If we get this far initialize the tree */
	tree := &sslPolicyTree{
		/* Limit the growth of the tree to mitigate CVE-2023-0464 */
		nodeMaximum: opensslPolicyTreeNodesMax,
	}

	/*
	 * http://tools.ietf.org/html/rfc5280#section-6.1.2, figure 3.
	 *
	 * The top level is implicitly for the trust anchor with valid expected
	 * policies of anyPolicy.  (RFC 5280 has the TA at depth 0 and the leaf at
	 * depth n, we have the leaf at depth 0 and the TA at depth n).
	 */
	tree.levels = make([]sslPolicyLevel, n+1)
	level := 0
	data := sslPolicyDataNew(nil, []byte(sslOIDContentAnyPolicy), false)
	if sslPolicyLevelAddNode(&tree.levels[level], data, nil, tree) == nil {
		return nil, x509PcyTreeInternal
	}

	/*
	 * In this pass initialize all the tree levels and whether anyPolicy and
	 * policy mapping are inhibited at each level.
	 */
	for i := n - 1; i >= 0; i-- {
		x := certs[i]
		exFlags := x.exFlags

		/* Access the cache which we now know exists */
		cache := sslPolicyCacheSet(x)

		level++
		lv := &tree.levels[level]
		lv.cert = x

		if cache.anyPolicy == nil {
			lv.flags |= X509_V_FLAG_INHIBIT_ANY
		}

		/* Determine inhibit any and inhibit map flags */
		if anySkip == 0 {
			/*
			 * Any matching allowed only if certificate is self issued and not
			 * the last in the chain.
			 */
			if exFlags&exflagSI == 0 || i == 0 {
				lv.flags |= X509_V_FLAG_INHIBIT_ANY
			}
		} else {
			if exFlags&exflagSI == 0 {
				anySkip--
			}
			if cache.anySkip >= 0 && cache.anySkip < int64(anySkip) {
				anySkip = int(cache.anySkip)
			}
		}

		if mapSkip == 0 {
			lv.flags |= X509_V_FLAG_INHIBIT_MAP
		} else {
			if exFlags&exflagSI == 0 {
				mapSkip--
			}
			if cache.mapSkip >= 0 && cache.mapSkip < int64(mapSkip) {
				mapSkip = int(cache.mapSkip)
			}
		}
	}

	return tree, ret
}

// sslPolicyTreeLinkMatchingNodes is tree_link_matching_nodes.
func sslPolicyTreeLinkMatchingNodes(tree *sslPolicyTree, curr int, data *sslPolicyData) bool {
	last := &tree.levels[curr-1]
	matched := false

	/* Iterate through all in nodes linking matches */
	for i := 0; i < len(last.nodes); i++ {
		node := last.nodes[i]
		if sslPolicyNodeMatch(last, node, data.validPolicy) {
			if sslPolicyLevelAddNode(&tree.levels[curr], data, node, tree) == nil {
				return false
			}
			matched = true
		}
	}
	if !matched && last.anyPolicy != nil {
		if sslPolicyLevelAddNode(&tree.levels[curr], data, last.anyPolicy, tree) == nil {
			return false
		}
	}
	return true
}

// sslPolicyTreeLinkNodes is tree_link_nodes (RFC3280 6.1.3(d)(1)).
func sslPolicyTreeLinkNodes(tree *sslPolicyTree, curr int, cache *sslPolicyCache) bool {
	for _, data := range cache.data {
		/* Look for matching nodes in previous level */
		if !sslPolicyTreeLinkMatchingNodes(tree, curr, data) {
			return false
		}
	}
	return true
}

// sslPolicyTreeAddUnmatched is tree_add_unmatched (RFC3280 6.1.3(d)(2)).
func sslPolicyTreeAddUnmatched(tree *sslPolicyTree, curr int, id []byte, node *sslPolicyNode) bool {
	if id == nil {
		id = node.data.validPolicy
	}

	/*
	 * Create a new node with qualifiers from anyPolicy and id from unmatched
	 * node.
	 */
	data := sslPolicyDataNew(nil, id, node.data.flags&policyDataFlagCritical != 0)
	/* Curr may not have anyPolicy */
	data.flags |= policyDataFlagSharedQualifiers
	return sslPolicyLevelAddNode(&tree.levels[curr], data, node, tree) != nil
}

// sslPolicyTreeLinkUnmatched is tree_link_unmatched.
func sslPolicyTreeLinkUnmatched(tree *sslPolicyTree, curr int, node *sslPolicyNode) bool {
	last := &tree.levels[curr-1]

	if last.flags&X509_V_FLAG_INHIBIT_MAP != 0 || node.data.flags&policyDataFlagMapped == 0 {
		/* If no policy mapping: matched if one child present */
		if node.nchild != 0 {
			return true
		}
		if !sslPolicyTreeAddUnmatched(tree, curr, nil, node) {
			return false
		}
		/* Add it */
	} else {
		/* If mapping: matched if one child per expected policy set */
		expset := node.data.expectedPolicySet
		if node.nchild == len(expset) {
			return true
		}
		/* Locate unmatched nodes */
		for _, oid := range expset {
			if sslPolicyLevelFindNode(&tree.levels[curr], node, oid) != nil {
				continue
			}
			if !sslPolicyTreeAddUnmatched(tree, curr, oid, node) {
				return false
			}
		}
	}
	return true
}

// sslPolicyTreeLinkAny is tree_link_any.
func sslPolicyTreeLinkAny(tree *sslPolicyTree, curr int, cache *sslPolicyCache) bool {
	last := &tree.levels[curr-1]

	for i := 0; i < len(last.nodes); i++ {
		if !sslPolicyTreeLinkUnmatched(tree, curr, last.nodes[i]) {
			return false
		}
	}
	/* Finally add link to anyPolicy */
	if last.anyPolicy != nil && sslPolicyLevelAddNode(&tree.levels[curr], cache.anyPolicy, last.anyPolicy, tree) == nil {
		return false
	}
	return true
}

// sslPolicyTreePrune is tree_prune: X509_PCY_TREE_VALID or
// X509_PCY_TREE_EMPTY.
func sslPolicyTreePrune(tree *sslPolicyTree, curr int) int {
	lv := &tree.levels[curr]
	if lv.flags&X509_V_FLAG_INHIBIT_MAP != 0 {
		for i := len(lv.nodes) - 1; i >= 0; i-- {
			node := lv.nodes[i]
			/* Delete any mapped data: see RFC3280 XXXX */
			if node.data.flags&policyDataFlagMapMask != 0 {
				node.parent.nchild--
				lv.nodes = append(lv.nodes[:i], lv.nodes[i+1:]...)
			}
		}
	}

	for {
		curr--
		lv = &tree.levels[curr]
		for i := len(lv.nodes) - 1; i >= 0; i-- {
			node := lv.nodes[i]
			if node.nchild == 0 {
				node.parent.nchild--
				lv.nodes = append(lv.nodes[:i], lv.nodes[i+1:]...)
			}
		}
		if lv.anyPolicy != nil && lv.anyPolicy.nchild == 0 {
			if lv.anyPolicy.parent != nil {
				lv.anyPolicy.parent.nchild--
			}
			lv.anyPolicy = nil
		}
		if curr == 0 {
			/* If we zapped anyPolicy at top then tree is empty */
			if lv.anyPolicy == nil {
				return x509PcyTreeEmpty
			}
			break
		}
	}
	return x509PcyTreeValid
}

// sslPolicyTreeAddAuthNode is tree_add_auth_node; the stack is found by
// node_cmp, the policy OID.
func sslPolicyTreeAddAuthNode(pnodes *[]*sslPolicyNode, pcy *sslPolicyNode) {
	if sslPolicyTreeFindSk(*pnodes, pcy.data.validPolicy) != nil {
		return
	}
	*pnodes = append(*pnodes, pcy)
}

// sslPolicyTreeCalculateAuthoritySet is tree_calculate_authority_set.
func sslPolicyTreeCalculateAuthoritySet(tree *sslPolicyTree) []*sslPolicyNode {
	var pnodes []*sslPolicyNode
	var addnodes *[]*sslPolicyNode

	curr := len(tree.levels) - 1

	/* If last level contains anyPolicy set is anyPolicy */
	if tree.levels[curr].anyPolicy != nil {
		sslPolicyTreeAddAuthNode(&tree.authPolicies, tree.levels[curr].anyPolicy)
		addnodes = &pnodes
	} else {
		/* Add policies to authority set */
		addnodes = &tree.authPolicies
	}

	curr = 0
	for i := 1; i < len(tree.levels); i++ {
		/*
		 * If no anyPolicy node on this level it can't appear on lower
		 * levels so end search.
		 */
		anyptr := tree.levels[curr].anyPolicy
		if anyptr == nil {
			break
		}
		curr++
		for _, node := range tree.levels[curr].nodes {
			if node.parent == anyptr {
				sslPolicyTreeAddAuthNode(addnodes, node)
			}
		}
	}
	if addnodes == &pnodes {
		return pnodes
	}
	return tree.authPolicies
}

// sslPolicyTreeCalculateUserSet is tree_calculate_user_set.
func sslPolicyTreeCalculateUserSet(tree *sslPolicyTree, policyOIDs [][]byte, authNodes []*sslPolicyNode) bool {
	/*
	 * Check if anyPolicy present in authority constrained policy set: this
	 * will happen if it is a leaf node.
	 */
	if len(policyOIDs) <= 0 {
		return true
	}

	anyPolicy := tree.levels[len(tree.levels)-1].anyPolicy

	for _, oid := range policyOIDs {
		if sslIsAnyPolicy(oid) {
			tree.flags |= policyFlagAnyPolicy
			return true
		}
	}

	for _, oid := range policyOIDs {
		node := sslPolicyTreeFindSk(authNodes, oid)
		if node == nil {
			if anyPolicy == nil {
				continue
			}
			/*
			 * Create a new node with policy ID from user set and qualifiers
			 * from anyPolicy.
			 */
			extra := sslPolicyDataNew(nil, oid, anyPolicy.data.flags&policyDataFlagCritical != 0)
			extra.flags = policyDataFlagSharedQualifiers | policyDataFlagExtraNode
			node = sslPolicyLevelAddNode(nil, extra, anyPolicy.parent, tree)
			if node == nil {
				return false
			}
		}
		tree.userPolicies = append(tree.userPolicies, node)
	}
	return true
}

// sslPolicyTreeEvaluate is tree_evaluate: X509_PCY_TREE_VALID,
// X509_PCY_TREE_EMPTY or X509_PCY_TREE_INTERNAL.
func sslPolicyTreeEvaluate(tree *sslPolicyTree) int {
	for i := 1; i < len(tree.levels); i++ {
		cache := sslPolicyCacheSet(tree.levels[i].cert)
		if !sslPolicyTreeLinkNodes(tree, i, cache) {
			return x509PcyTreeInternal
		}
		if tree.levels[i].flags&X509_V_FLAG_INHIBIT_ANY == 0 && !sslPolicyTreeLinkAny(tree, i, cache) {
			return x509PcyTreeInternal
		}
		if ret := sslPolicyTreePrune(tree, i); ret != x509PcyTreeValid {
			return ret
		}
	}
	return x509PcyTreeValid
}

// sslX509PolicyCheck is X509_policy_check without the returned tree:
// X509_PCY_TREE_FAILURE, X509_PCY_TREE_INVALID, X509_PCY_TREE_INTERNAL or
// X509_PCY_TREE_VALID, and the explicit policy indicator.
func sslX509PolicyCheck(certs []*sslX509, policyOIDs [][]byte, flags uint64) (int, bool) {
	tree, initRet := sslPolicyTreeInit(certs, flags)
	if initRet <= 0 {
		return initRet, false
	}

	explicit := false
	if initRet&x509PcyTreeExplicit == 0 {
		if initRet&x509PcyTreeEmpty != 0 {
			return x509PcyTreeValid, false
		}
	} else {
		explicit = true
		/* Tree empty and requireExplicit True: Error */
		if initRet&x509PcyTreeEmpty != 0 {
			return x509PcyTreeFailure, explicit
		}
	}

	ret := sslPolicyTreeEvaluate(tree)
	if ret <= 0 {
		return x509PcyTreeInternal, explicit
	}

	if ret == x509PcyTreeEmpty {
		if initRet&x509PcyTreeExplicit != 0 {
			return x509PcyTreeFailure, explicit
		}
		return x509PcyTreeValid, explicit
	}

	/* Tree is not empty: continue */
	authNodes := sslPolicyTreeCalculateAuthoritySet(tree)
	sort.SliceStable(authNodes, func(i, j int) bool {
		return sslOBJCmp(authNodes[i].data.validPolicy, authNodes[j].data.validPolicy) < 0
	})
	if !sslPolicyTreeCalculateUserSet(tree, policyOIDs, authNodes) {
		return x509PcyTreeInternal, explicit
	}

	if initRet&x509PcyTreeExplicit != 0 {
		/* X509_policy_tree_get0_user_policies */
		nodes := tree.userPolicies
		if tree.flags&policyFlagAnyPolicy != 0 {
			nodes = tree.authPolicies
		}
		if len(nodes) <= 0 {
			return x509PcyTreeFailure, explicit
		}
	}
	return x509PcyTreeValid, explicit
}
