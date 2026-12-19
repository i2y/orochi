// Translation of src/binary32/log10/log10f.c of CORE-MATH (doc.go).
//
// Correctly-rounded radix-10 logarithm function for binary32 value.
//
// Copyright (c) 2022-2026 Alexei Sibidanov <sibid@uvic.ca>.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import (
	"math"
	"math/bits"
)

func log10f_as_special(x float32) float32 {
	ux := math.Float32bits(x)
	ax := ux << 1
	if ax == 0 { // x = +/-0.0
		// feraiseexcept(FE_DIVBYZERO): the division of 1 by 0
		fenvSink = float64(1 / volatile32(0))
		return math.Float32frombits(0x1ff << 23)
	}
	if ux == 0x7f800000 {
		return x // x=+inf
	}
	if ax > 0xff000000 {
		return x + x // x=nan
	}
	// feraiseexcept(FE_INVALID): the division 0 / 0
	z := volatile32(0)
	fenvSink = float64(z / z)
	return math.Float32frombits(0x1ff8 << 19) // x<0
}

// reciprocal of 1+i/64 (i=0..64) rounded to 29 bits
var log10f_tr = [...]float64{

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
	0x1.0842108p-1, 0x1.0624dd3p-1, 0x1.041041p-1, 0x1.0204081p-1,
	0.5,
}

// logarithms of the reciprocals with offset
var log10f_tl = [...]float64{

	-0x1.2p-46, 0x1.b947689310dfap-8, 0x1.b5e909c96d11bp-7, 0x1.45f4f59ed1e08p-6,
	0x1.af5f92cbd8bc1p-6, 0x1.0ba01a606dcdep-5, 0x1.3ed119b9a29cdp-5, 0x1.714834298ed14p-5,
	0x1.a30a9d983564cp-5, 0x1.d41d512670665p-5, 0x1.02428c0f65442p-4, 0x1.1a23444eecb67p-4,
	0x1.31b30543f4bddp-4, 0x1.48f3ed39bfc2dp-4, 0x1.5fe8049a0e34bp-4, 0x1.769140a6a9f3p-4,
	0x1.8cf1836c98bdbp-4, 0x1.a30a9d55540cap-4, 0x1.b8de4d1ee8167p-4, 0x1.ce6e4202ca20fp-4,
	0x1.e3bc1accacd3p-4, 0x1.f8c9683b5aafdp-4, 0x1.06cbd68ca9a03p-3, 0x1.11142f19df6c5p-3,
	0x1.1b3e71fa7a913p-3, 0x1.254b4d37a4677p-3, 0x1.2f3b6912cbe9cp-3, 0x1.390f68311581ap-3,
	0x1.42c7e7fffc53dp-3, 0x1.4c65808c78cd1p-3, 0x1.55e8c50751beap-3, 0x1.5f52445dec36cp-3,
	0x1.68a288c3f1195p-3, 0x1.71da17bdf0cadp-3, 0x1.7af973608af6ep-3, 0x1.84011952a250ep-3,
	0x1.8cf1837a7e9f4p-3, 0x1.95cb2891e436ap-3, 0x1.9e8e7b0f86974p-3, 0x1.a73beaa5db121p-3,
	0x1.afd3e39455867p-3, 0x1.b856cf060d985p-3, 0x1.c0c5134de1f9p-3, 0x1.c91f1371bc934p-3,
	0x1.d1652ffcd3ee8p-3, 0x1.d997c6f635e09p-3, 0x1.e1b733ab90edp-3, 0x1.e9c3ceadac7ebp-3,
	0x1.f1bdeec43a29ap-3, 0x1.f9a5e7a5fa392p-3, 0x1.00be05ac02ef5p-2, 0x1.04a054d81a29ep-2,
	0x1.087a0835957c5p-2, 0x1.0c4b4570994e1p-2, 0x1.101431aa1fe1bp-2, 0x1.13d4f08b98da2p-2,
	0x1.178da53edb85cp-2, 0x1.1b3e71e9f9d22p-2, 0x1.1ee777defdeb7p-2, 0x1.2288d7b48e205p-2,
	0x1.2622b0f52e469p-2, 0x1.29b522a4c62dep-2, 0x1.2d404b0e30f4ap-2, 0x1.30c4478f3fbafp-2,
	0x1.34413509f78dfp-2,
}

// 10^n, as the float32 and not as its bits: the C's union
var log10f_st = [...]float32{
	0x1.2a05f2p+33, 0x1.4p+3, 0x1.9p+6, 0, 0x1.f4p+9, 0, 0x1.388p+13, 0x1.86ap+16,
	0, 0x1.e848p+19, 0, 0x1.312dp+23, 0x1.7d784p+26, 0, 0x1.dcd65p+29, 0x1p+0}

var log10f_b = [...]float64{
	0x1.bcb7b15d35067p-2, -0x1.bcbb1cd29cbafp-3, 0x1.2870e2624ce4ep-3}

var log10f_c = [...]float64{
	0x1.bcb7b1526e50ep-2, -0x1.bcb7b1526e53dp-3, 0x1.287a7636f3fa2p-3, -0x1.bcb7b146a14b3p-4,
	0x1.63c627d5219cbp-4, -0x1.2880736c8762dp-4, 0x1.fc1ecf913961ap-5}

// Log10f is cr_log10f: the base 10 logarithm of x, correctly rounded.
func Log10f(x float32) float32 {
	tr, tl, b, c := &log10f_tr, &log10f_tl, &log10f_b, &log10f_c
	// ln(2)/ln(10)
	const ln10, ln10h, ln10l = 0x1.34413509f79ffp-2, 0x1.34413509f7ap-2, -0x1.0cee0ed4ca7e9p-54
	ux := math.Float32bits(x)
	if ux >= 0x7f800000 {
		return log10f_as_special(x) // <=-0, nan, inf
	}
	if ux == math.Float32bits(log10f_st[(ux>>24)&0xf]) { // x = 10^n
		je := uint32(int32(ux)>>23) - 126
		je = (je * 0x4d104d4) >> 28
		return float32(je)
	}
	if ux < 0x00800000 {
		if ux == 0 {
			return log10f_as_special(x) // x=+0
		}
		// subnormal
		n := bits.LeadingZeros32(ux) - 8
		ux <<= n
		ux -= uint32(n) << 23
	}
	e := int(int32(ux)>>23) - 127
	m := int64(ux & (1<<23 - 1))
	j := (m + 1<<(23-7)) >> (23 - 6)
	tzu := uint64(m)<<(52-23) | uint64(0x3ff)<<52
	z := float64(math.Float64frombits(tzu)*tr[j]) - 1
	z2 := float64(z * z)
	fe := float64(e)
	r := ((float64(fe*ln10) + tl[j]) + float64(z*b[0])) + float64(z2*(b[1]+float64(z*b[2])))
	ub := float32(r)
	lb := float32(r + 0x1.af23fp-34)
	if ub != lb {
		f := float64(z * ((c[0] + float64(z*c[1])) + float64(z2*((c[2]+float64(z*c[3]))+float64(z2*((c[4]+float64(z*c[5]))+float64(z2*c[6])))))))
		f += float64(ln10l * fe)
		f += tl[j] - tl[0]
		el := float64(fe * ln10h)
		r = el + f
		ub = float32(r)
		tzu = math.Float64bits(r)
		if tzu&(1<<28-1) == 0 {
			dr := (el - r) + f
			r += float64(dr * 32)
			ub = float32(r)
		}
	}
	return ub
}
