// Translation of src/binary32/log2/log2f.c of CORE-MATH (doc.go).
//
// Correctly-rounded binary logarithm function for binary32 value.
//
// Copyright (c) 2022-2026 Alexei Sibidanov <sibid@uvic.ca>
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import (
	"math"
	"math/bits"
)

//go:noinline
func log2f_as_special(x float32) float32 {
	tu := math.Float32bits(x)
	ux := tu
	ax := ux << 1
	if ax == 0 { // +/-0.0
		return float32(volatile32(-1.0) / volatile32(0.0)) // to raise FE_DIVBYZERO
	}
	if ux == 0x7f800000 {
		return x // +inf
	}
	if ax > 0xff000000 {
		return x + x // nan
	}
	return float32(volatile32(0.0) / volatile32(0.0)) // to raise FE_INVALID and return nan
}

var log2f_ix = [...]float64{
	0x1p+0, 0x1.f81f82p-1, 0x1.f07c1fp-1, 0x1.e9131acp-1,
	0x1.e1e1e1ep-1, 0x1.dae6077p-1, 0x1.d41d41dp-1, 0x1.cd85689p-1,
	0x1.c71c71cp-1, 0x1.c0e0704p-1, 0x1.bacf915p-1, 0x1.b4e81b5p-1,
	0x1.af286bdp-1, 0x1.a98ef6p-1, 0x1.a41a41ap-1, 0x1.9ec8e95p-1,
	0x1.999999ap-1, 0x1.948b0fdp-1, 0x1.8f9c19p-1, 0x1.8acb90fp-1,
	0x1.8618618p-1, 0x1.8181818p-1, 0x1.7d05f41p-1, 0x1.78a4c81p-1,
	0x1.745d174p-1, 0x1.702e05cp-1, 0x1.6c16c17p-1, 0x1.6816817p-1,
	0x1.642c859p-1, 0x1.605816p-1, 0x1.5c9882cp-1, 0x1.58ed231p-1,
	0x1.5555555p-1, 0x1.51d07ebp-1, 0x1.4e5e0a7p-1, 0x1.4afd6ap-1,
	0x1.47ae148p-1, 0x1.446f865p-1, 0x1.4141414p-1, 0x1.3e22cbdp-1,
	0x1.3b13b14p-1, 0x1.3813814p-1, 0x1.3521cfbp-1, 0x1.323e34ap-1,
	0x1.2f684bep-1, 0x1.2c9fb4ep-1, 0x1.29e412ap-1, 0x1.27350b9p-1,
	0x1.2492492p-1, 0x1.21fb781p-1, 0x1.1f7047ep-1, 0x1.1cf06aep-1,
	0x1.1a7b961p-1, 0x1.1811812p-1, 0x1.15b1e5fp-1, 0x1.135c811p-1,
	0x1.1111111p-1, 0x1.0ecf56cp-1, 0x1.0c9715p-1, 0x1.0a6810ap-1,
	0x1.0842108p-1, 0x1.0624dd3p-1, 0x1.041041p-1, 0x1.0204081p-1, 0.5,
}

var log2f_lix = [...]float64{
	0x0p+0, -0x1.6e7966ead8ac5p-6, -0x1.6bad38119a13ap-5, -0x1.0eb389ee9f56p-4,
	-0x1.663f6fc3a678dp-4, -0x1.bc8423d408321p-4, -0x1.08c588e79f8e9p-3, -0x1.32ae9e28fc362p-3,
	-0x1.5c01a3cde7f74p-3, -0x1.84c2bccf005a9p-3, -0x1.acf5e2c156d8fp-3, -0x1.d49ee4b90c47cp-3,
	-0x1.fbc16b67c143bp-3, -0x1.11307dc445fecp-2, -0x1.24407abf4dc03p-2, -0x1.37124cede831fp-2,
	-0x1.49a784a5bc715p-2, -0x1.5c01a3965cc38p-2, -0x1.6e221cc2bb868p-2, -0x1.800a564aa10b6p-2,
	-0x1.91bba8a906b7fp-2, -0x1.a33760adbb56ep-2, -0x1.b47ebf91d417cp-2, -0x1.c592faf028f8ep-2,
	-0x1.d6753e1a43e85p-2, -0x1.e726aa2157f61p-2, -0x1.f7a8567cd1cbdp-2, -0x1.03fda8a93ea1cp-1,
	-0x1.0c10500ed4feep-1, -0x1.140c9fb5a8f7fp-1, -0x1.1bf311daefb44p-1, -0x1.23c41d317edc1p-1,
	-0x1.2b80347f8250cp-1, -0x1.3327c6a752222p-1, -0x1.3abb3fb080128p-1, -0x1.423b07f5114e5p-1,
	-0x1.49a784b14715p-1, -0x1.5101187e9b871p-1, -0x1.5848226c6c7c3p-1, -0x1.5f7cff3de8f2ap-1,
	-0x1.66a008d8ede91p-1, -0x1.6db19694a04aap-1, -0x1.74b1fd6b5e715p-1, -0x1.7ba18f99ce2a5p-1,
	-0x1.82809d4d79ba9p-1, -0x1.894f749cf5047p-1, -0x1.900e615bac2f7p-1, -0x1.96bdad16f516p-1,
	-0x1.9d5d9fe08baefp-1, -0x1.a3ee7f3e4a7ebp-1, -0x1.aa708f4de7fep-1, -0x1.b0e4125ca68fep-1,
	-0x1.b74948f9a72bp-1, -0x1.bda071b77c9e2p-1, -0x1.c3e9ca4193f99p-1, -0x1.ca258dd397814p-1,
	-0x1.d053f6d543325p-1, -0x1.d6753dfedaa39p-1, -0x1.dc899aa874b31p-1, -0x1.e29142f2e8b3dp-1,
	-0x1.e88c6b41b14aep-1, -0x1.ee7b4718b4414p-1, -0x1.f45e08c87b09p-1, -0x1.fa34e117d8785p-1,
	-0x1p+0,
}
var log2f_b = [...]float64{
	0x1.7154765bab2b5p+0, -0x1.71574d6939f6cp-1, 0x1.ec60b584ca47fp-2,
}
var log2f_c = [...]float64{
	0x1.71547652b8314p+0, -0x1.71547652b7f67p-1, 0x1.ec709db872c63p-2,
	-0x1.715476b064cdfp-2, 0x1.277c72c15441fp-2, -0x1.ec4ff35b64c31p-3,
}

// Log2f is cr_log2f: log2(x), correctly rounded to float32.
func Log2f(x float32) float32 {
	ux := math.Float32bits(x)
	if ux >= 0x7f800000 {
		return log2f_as_special(x) // <=-0, nan, inf
	}
	if ux < (1 << 23) { // subnormal
		if ux == 0 {
			return log2f_as_special(x) // +0
		}
		n := bits.LeadingZeros32(ux) - 8
		ux <<= n
		ux -= uint32(n) << 23
	}
	e := int((int32(ux) >> 23) - 0x7f)
	m := ux & (^uint32(0) >> 9)
	if m == 0 {
		return float32(e)
	}
	j := int32((m + (1 << (23 - 7))) >> (23 - 6))
	xd := math.Float64frombits(uint64(m)<<(52-23) | 0x3ff<<52)
	z := float64(xd*log2f_ix[j]) - 1.0
	z2 := float64(z * z)
	el := float64(e) - log2f_lix[j]
	f := (el + float64(z*log2f_b[0])) + float64(z2*(log2f_b[1]+float64(z*log2f_b[2])))
	lb := float32(f)
	ub := float32(f + 0x1.661p-32)
	if lb == ub {
		return lb
	}
	c0 := log2f_c[0] + float64(z*log2f_c[1])
	c2 := log2f_c[2] + float64(z*log2f_c[3])
	c4 := log2f_c[4] + float64(z*log2f_c[5])
	c0 += float64(z2 * (c2 + float64(z2*c4)))
	return float32(el + float64(z*c0))
}
