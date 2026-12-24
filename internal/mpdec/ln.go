// The notice of Modules/_decimal/libmpdec (the same text heads each of its C files, as mpdecimal.c has it):
/*
 * Copyright (c) 2008-2020 Stefan Krah. All rights reserved.
 *
 * Redistribution and use in source and binary forms, with or without
 * modification, are permitted provided that the following conditions
 * are met:
 *
 * 1. Redistributions of source code must retain the above copyright
 *    notice, this list of conditions and the following disclaimer.
 *
 * 2. Redistributions in binary form must reproduce the above copyright
 *    notice, this list of conditions and the following disclaimer in the
 *    documentation and/or other materials provided with the distribution.
 *
 * THIS SOFTWARE IS PROVIDED BY THE AUTHOR AND CONTRIBUTORS "AS IS" AND
 * ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
 * IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
 * ARE DISCLAIMED.  IN NO EVENT SHALL THE AUTHOR OR CONTRIBUTORS BE LIABLE
 * FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
 * DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS
 * OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION)
 * HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT
 * LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY
 * OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF
 * SUCH DAMAGE.
 */

// Translates mpd_qln, _mpd_qln, mpd_qln10, mpd_qlog10, _mpd_qlog10 and
// ln_schedule_prec of mpdecimal.c. The ln10 constant and the lnapprox
// initial-value table are copied verbatim (the constant as its decimal
// digit string).
package mpdec

// ln10Digits is the coefficient of _mpd_ln10: ln(10) * 10**1215 as a
// decimal integer (MPD_MINALLOC_MAX*MPD_RDIGITS = 1216 digits).
const ln10Digits = "2302585092994045684017991454684364207601101488628772976033327900967572609677352480235997205089598298341967784042286248633409525465082806756666287369098781689482907208325554680843799894826233198528393505308965377732628846163366222287698219886746543667474404243274365155048934314939391479619404400222105101714174800368808401264708068556774321622835522011480466371565912137345074785694768346361679210180644507064800027750268491674655058685693567342067058113642922455440575892572420824131469568901675894025677631135691929203337658714166023010570308963457207544037084746994016826928280848118428931484852494864487192780967627127577539702766860595249671667418348570442250719796500471495105049221477656763693866297697952211071826454973477266242570942932258279850258550978526538320760672631716430950599508780752371033310119785754733154142180842754386359177811705430982748238504564801909561029929182431823752535770975053956518769751037497088869218020518933950723853920514463419726528728696511086257149219884997874887377134568620916705849807828059751193854445009978131146915934666241071846692310107598438319191292230792503747298650929009880391941702654416816335727555703151596113564846546190897042819763365836983716328982174407"

const ln10Len = int64(1216)

var ln10Coeff = coeffFromDigits(nil, ln10Digits)

// ln10Mpd is the constant _mpd_ln10.
func ln10Mpd() Mpd {
	return settripleCoeff(MPD_POS, ln10Coeff, -(ln10Len - 1))
}

var lnapprox = [900]uint16{
	0, 10, 20, 30, 39, 49, 58, 68, 77, 86, 95, 104, 113, 122, 131,
	140, 148, 157, 166, 174, 182, 191, 199, 207, 215, 223, 231, 239, 247, 255,
	262, 270, 278, 285, 293, 300, 308, 315, 322, 329, 336, 344, 351, 358, 365,
	372, 378, 385, 392, 399, 406, 412, 419, 425, 432, 438, 445, 451, 457, 464,
	470, 476, 482, 489, 495, 501, 507, 513, 519, 525, 531, 536, 542, 548, 554,
	560, 565, 571, 577, 582, 588, 593, 599, 604, 610, 615, 621, 626, 631, 637,
	642, 647, 652, 658, 663, 668, 673, 678, 683, 688, 693, 698, 703, 708, 713,
	718, 723, 728, 732, 737, 742, 747, 751, 756, 761, 766, 770, 775, 779, 784,
	788, 793, 798, 802, 806, 811, 815, 820, 824, 829, 833, 837, 842, 846, 850,
	854, 859, 863, 867, 871, 876, 880, 884, 888, 892, 896, 900, 904, 908, 912,
	916, 920, 924, 928, 932, 936, 940, 944, 948, 952, 956, 959, 963, 967, 971,
	975, 978, 982, 986, 990, 993, 997, 1001, 1004, 1008, 1012, 1015, 1019, 1022, 1026,
	1030, 1033, 1037, 1040, 1044, 1047, 1051, 1054, 1058, 1061, 1065, 1068, 1072, 1075, 1078,
	1082, 1085, 1089, 1092, 1095, 1099, 1102, 1105, 1109, 1112, 1115, 1118, 1122, 1125, 1128,
	1131, 1135, 1138, 1141, 1144, 1147, 1151, 1154, 1157, 1160, 1163, 1166, 1169, 1172, 1176,
	1179, 1182, 1185, 1188, 1191, 1194, 1197, 1200, 1203, 1206, 1209, 1212, 1215, 1218, 1221,
	1224, 1227, 1230, 1233, 1235, 1238, 1241, 1244, 1247, 1250, 1253, 1256, 1258, 1261, 1264,
	1267, 1270, 1273, 1275, 1278, 1281, 1284, 1286, 1289, 1292, 1295, 1297, 1300, 1303, 1306,
	1308, 1311, 1314, 1316, 1319, 1322, 1324, 1327, 1330, 1332, 1335, 1338, 1340, 1343, 1345,
	1348, 1351, 1353, 1356, 1358, 1361, 1364, 1366, 1369, 1371, 1374, 1376, 1379, 1381, 1384,
	1386, 1389, 1391, 1394, 1396, 1399, 1401, 1404, 1406, 1409, 1411, 1413, 1416, 1418, 1421,
	1423, 1426, 1428, 1430, 1433, 1435, 1437, 1440, 1442, 1445, 1447, 1449, 1452, 1454, 1456,
	1459, 1461, 1463, 1466, 1468, 1470, 1472, 1475, 1477, 1479, 1482, 1484, 1486, 1488, 1491,
	1493, 1495, 1497, 1500, 1502, 1504, 1506, 1509, 1511, 1513, 1515, 1517, 1520, 1522, 1524,
	1526, 1528, 1530, 1533, 1535, 1537, 1539, 1541, 1543, 1545, 1548, 1550, 1552, 1554, 1556,
	1558, 1560, 1562, 1564, 1567, 1569, 1571, 1573, 1575, 1577, 1579, 1581, 1583, 1585, 1587,
	1589, 1591, 1593, 1595, 1597, 1599, 1601, 1603, 1605, 1607, 1609, 691, 689, 687, 685,
	683, 681, 679, 677, 675, 673, 671, 669, 668, 666, 664, 662, 660, 658, 656,
	654, 652, 650, 648, 646, 644, 642, 641, 639, 637, 635, 633, 631, 629, 627,
	626, 624, 622, 620, 618, 616, 614, 612, 611, 609, 607, 605, 603, 602, 600,
	598, 596, 594, 592, 591, 589, 587, 585, 583, 582, 580, 578, 576, 574, 573,
	571, 569, 567, 566, 564, 562, 560, 559, 557, 555, 553, 552, 550, 548, 546,
	545, 543, 541, 540, 538, 536, 534, 533, 531, 529, 528, 526, 524, 523, 521,
	519, 518, 516, 514, 512, 511, 509, 508, 506, 504, 502, 501, 499, 498, 496,
	494, 493, 491, 489, 488, 486, 484, 483, 481, 480, 478, 476, 475, 473, 472,
	470, 468, 467, 465, 464, 462, 460, 459, 457, 456, 454, 453, 451, 449, 448,
	446, 445, 443, 442, 440, 438, 437, 435, 434, 432, 431, 429, 428, 426, 425,
	423, 422, 420, 419, 417, 416, 414, 412, 411, 410, 408, 406, 405, 404, 402,
	400, 399, 398, 396, 394, 393, 392, 390, 389, 387, 386, 384, 383, 381, 380,
	378, 377, 375, 374, 372, 371, 370, 368, 367, 365, 364, 362, 361, 360, 358,
	357, 355, 354, 352, 351, 350, 348, 347, 345, 344, 342, 341, 340, 338, 337,
	336, 334, 333, 331, 330, 328, 327, 326, 324, 323, 322, 320, 319, 318, 316,
	315, 313, 312, 311, 309, 308, 306, 305, 304, 302, 301, 300, 298, 297, 296,
	294, 293, 292, 290, 289, 288, 286, 285, 284, 282, 281, 280, 278, 277, 276,
	274, 273, 272, 270, 269, 268, 267, 265, 264, 263, 261, 260, 259, 258, 256,
	255, 254, 252, 251, 250, 248, 247, 246, 245, 243, 242, 241, 240, 238, 237,
	236, 234, 233, 232, 231, 229, 228, 227, 226, 224, 223, 222, 221, 219, 218,
	217, 216, 214, 213, 212, 211, 210, 208, 207, 206, 205, 203, 202, 201, 200,
	198, 197, 196, 195, 194, 192, 191, 190, 189, 188, 186, 185, 184, 183, 182,
	180, 179, 178, 177, 176, 174, 173, 172, 171, 170, 168, 167, 166, 165, 164,
	162, 161, 160, 159, 158, 157, 156, 154, 153, 152, 151, 150, 148, 147, 146,
	145, 144, 143, 142, 140, 139, 138, 137, 136, 135, 134, 132, 131, 130, 129,
	128, 127, 126, 124, 123, 122, 121, 120, 119, 118, 116, 115, 114, 113, 112,
	111, 110, 109, 108, 106, 105, 104, 103, 102, 101, 100, 99, 98, 97, 95,
	94, 93, 92, 91, 90, 89, 88, 87, 86, 84, 83, 82, 81, 80, 79,
	78, 77, 76, 75, 74, 73, 72, 70, 69, 68, 67, 66, 65, 64, 63,
	62, 61, 60, 59, 58, 57, 56, 54, 53, 52, 51, 50, 49, 48, 47,
	46, 45, 44, 43, 42, 41, 40, 39, 38, 37, 36, 35, 34, 33, 31,
	30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18, 17, 16,
	15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1,
}

func lnSchedulePrec(klist []int64, maxprec, initprec int64) int {
	if maxprec <= initprec {
		return -1
	}
	i := 0
	k := maxprec
	for {
		k = (k + 2) / 2
		klist[i] = k
		i++
		if k <= initprec {
			break
		}
	}
	return i - 1
}

// Qln10 is mpd_qln10(): log(10) with ulp error < 1 at precision prec.
func Qln10(prec int64, wk *Work, status *uint32) Mpd {
	shift := ln10Len - prec
	if shift < 0 {
		shift = 0
	}
	c := ln10Mpd()
	result, rnd := shiftrMpd(wk, &c, shift)
	result.Exp = -(result.Digits - 1)

	maxcontext := maxcontextWith(wk)
	if prec < ln10Len {
		maxcontext.Prec = prec
		result = result.applyRoundExcess(rnd, &maxcontext, status)
		*status |= MPD_Inexact | MPD_Rounded
		return result
	}

	varcontext := maxcontextWith(wk)
	varcontext.Round = MPD_ROUND_TRUNC

	var klist [MPD_MAX_PREC_LOG2]int64
	static10 := Settriple(MPD_POS, 10, 0)
	i := lnSchedulePrec(klist[:], prec+2, -result.Exp)
	for ; i >= 0; i-- {
		varcontext.Prec = 2*klist[i] + 3
		result.Flags ^= MPD_NEG
		tmp := qexpInner(&result, &varcontext, status)
		result.Flags ^= MPD_NEG
		tmp = Qmul(&static10, &tmp, &varcontext, status)
		tmp = Qsub(&tmp, &mpdOne, &maxcontext, status)
		result = Qadd(&result, &tmp, &maxcontext, status)
		if result.isspecial() {
			break
		}
	}
	maxcontext.Prec = prec
	return Qfinalize(result, &maxcontext, status)
}

// msdigits3 is _mpd_get_msdigits(..., 3): the three most significant
// coefficient digits as an integer.
func msdigits3(a *Mpd) uint64 {
	x := uint64(0)
	for i := int64(0); i < 3 && i < a.Digits; i++ {
		x = x*10 + a.Coeff.digitAt(a.Digits-1-i)
	}
	return x
}

// qlnInner is _mpd_qln().
func qlnInner(a *Mpd, ctx *Context, status *uint32) Mpd {
	v := Qcopy(a, status)

	// Initial approximation from the three most significant digits.
	x := msdigits3(&v)
	if x < 10 {
		x *= 10
	}
	if x < 100 {
		x *= 10
	}
	x -= 100

	aDigits := a.Digits
	aExp := a.Exp

	z := Settriple(MPD_POS, uint64(lnapprox[x]), -3)
	var t int64
	if x <= 400 {
		v.Exp = -(aDigits - 1)
		t = aExp + aDigits - 1
	} else {
		v.Exp = -aDigits
		t = aExp + aDigits
		z.Flags |= MPD_NEG
	}

	maxcontext := maxcontextWith(ctx.Work)
	varcontext := maxcontextWith(ctx.Work)
	varcontext.Round = MPD_ROUND_TRUNC

	maxprec := ctx.Prec + 2
	if t == 0 && (x <= 15 || x >= 800) {
		cmp := cmpNumeric(ctx.Work, &v, &mpdOne)
		tmp := Qsub(&v, &mpdOne, &maxcontext, &maxcontext.Status)
		if maxcontext.Status&MPD_Errors != 0 {
			*status |= MPD_Inexact | MPD_Rounded
			return Seterror(maxcontext.Status&MPD_Errors, status)
		}
		if cmp < 0 {
			tmp.Exp++
		}
		if tmp.adjexp() < ctx.etiny() {
			*status |= MPD_Inexact | MPD_Rounded
			sign := uint8(MPD_POS)
			if cmp < 0 {
				sign = MPD_NEG
			}
			return Settriple(sign, 1, ctx.etiny()-1)
		}
		tmp.Exp--
		if tmp.adjexp() < 0 {
			maxprec -= tmp.adjexp()
		}
	}

	var klist [MPD_MAX_PREC_LOG2]int64
	i := lnSchedulePrec(klist[:], maxprec, 2)
	for ; i >= 0; i-- {
		varcontext.Prec = 2*klist[i] + 3
		z.Flags ^= MPD_NEG
		tmp := qexpInner(&z, &varcontext, status)
		z.Flags ^= MPD_NEG

		if v.Digits > varcontext.Prec {
			shift := v.Digits - varcontext.Prec
			vtmp, _ := shiftrMpd(ctx.Work, &v, shift)
			vtmp.Exp += shift
			tmp = Qmul(&vtmp, &tmp, &varcontext, status)
		} else {
			tmp = Qmul(&v, &tmp, &varcontext, status)
		}

		tmp = Qsub(&tmp, &mpdOne, &maxcontext, status)
		z = Qadd(&z, &tmp, &maxcontext, status)
		if z.isspecial() {
			break
		}
	}

	ln10 := Qln10(maxprec+1, ctx.Work, status)
	tmp := QmulI64(&ln10, t, &maxcontext, status)
	result := Qadd(&tmp, &z, &maxcontext, status)

	*status |= MPD_Inexact | MPD_Rounded
	return result
}

// Qln is mpd_qln().
func Qln(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		if a.isnegative() {
			return Seterror(MPD_Invalid_operation, status)
		}
		return Setspecial(MPD_POS, MPD_INF)
	}
	if a.iszerocoeff() {
		return Setspecial(MPD_NEG, MPD_INF)
	}
	if a.isnegative() {
		return Seterror(MPD_Invalid_operation, status)
	}
	if cmpNumeric(ctx.Work, a, &mpdOne) == 0 {
		return Settriple(MPD_POS, 0, 0)
	}

	adjexp := a.adjexp()
	t := adjexp
	if adjexp < 0 {
		t = -adjexp - 1
	}
	t *= 2
	if expDigits(t)-1 > ctx.Emax {
		*status |= MPD_Overflow | MPD_Inexact | MPD_Rounded
		sign := uint8(MPD_POS)
		if adjexp < 0 {
			sign = MPD_NEG
		}
		return Setspecial(sign, MPD_INF)
	}

	workctx := *ctx
	workctx.Round = MPD_ROUND_HALF_EVEN

	if ctx.Allcr != 0 {
		workctx.Clamp = 0
		prec := ctx.Prec + 3
		var result Mpd
		for {
			workctx.Prec = prec
			result = qlnInner(a, &workctx, status)
			ulp := Settriple(MPD_POS, 1, result.Exp+result.Digits-workctx.Prec)

			workctx.Prec = ctx.Prec
			t1 := Qadd(&result, &ulp, &workctx, &workctx.Status)
			t2 := Qsub(&result, &ulp, &workctx, &workctx.Status)
			cmpstatus := uint32(0)
			if result.isspecial() || result.iszerocoeff() || Qcmp(&t1, &t2, ctx.Work, &cmpstatus) == 0 {
				workctx.Clamp = ctx.Clamp
				CheckUnderflow(&result, &workctx, status)
				return Qfinalize(result, &workctx, status)
			}
			prec += MPD_RDIGITS
		}
	}
	result := qlnInner(a, &workctx, status)
	CheckUnderflow(&result, &workctx, status)
	return Qfinalize(result, &workctx, status)
}

// qlog10Inner is _mpd_qlog10().
func qlog10Inner(a *Mpd, ctx *Context, status *uint32, finalize bool) Mpd {
	workctx := maxcontextWith(ctx.Work)
	workctx.Prec = ctx.Prec + 3
	result := qlnInner(a, &workctx, status)
	ln10 := Qln10(workctx.Prec, ctx.Work, status)

	finctx := workctx
	if finalize {
		finctx = *ctx
		finctx.Round = MPD_ROUND_HALF_EVEN
	}
	return Qdiv(&result, &ln10, &finctx, status)
}

// Qlog10 is mpd_qlog10().
func Qlog10(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		if a.isnegative() {
			return Seterror(MPD_Invalid_operation, status)
		}
		return Setspecial(MPD_POS, MPD_INF)
	}
	if a.iszerocoeff() {
		return Setspecial(MPD_NEG, MPD_INF)
	}
	if a.isnegative() {
		return Seterror(MPD_Invalid_operation, status)
	}
	workctx := *ctx
	workctx.Round = MPD_ROUND_HALF_EVEN

	if coeffIsPow10(a.Coeff) {
		adjexp := a.adjexp()
		sign := uint8(MPD_POS)
		if adjexp < 0 {
			sign = MPD_NEG
			adjexp = -adjexp
		}
		r := Settriple(sign, uint64(adjexp), 0)
		return Qfinalize(r, &workctx, status)
	}

	adjexp := a.adjexp()
	t := adjexp
	if adjexp < 0 {
		t = -adjexp - 1
	}
	if expDigits(t)-1 > ctx.Emax {
		*status |= MPD_Overflow | MPD_Inexact | MPD_Rounded
		sign := uint8(MPD_POS)
		if adjexp < 0 {
			sign = MPD_NEG
		}
		return Setspecial(sign, MPD_INF)
	}

	if ctx.Allcr != 0 {
		workctx.Clamp = 0
		prec := ctx.Prec + 3
		var result Mpd
		for {
			workctx.Prec = prec
			result = qlog10Inner(a, &workctx, status, false)
			ulp := Settriple(MPD_POS, 1, result.Exp+result.Digits-workctx.Prec)

			workctx.Prec = ctx.Prec
			t1 := Qadd(&result, &ulp, &workctx, &workctx.Status)
			t2 := Qsub(&result, &ulp, &workctx, &workctx.Status)
			cmpstatus := uint32(0)
			if result.isspecial() || result.iszerocoeff() || Qcmp(&t1, &t2, ctx.Work, &cmpstatus) == 0 {
				workctx.Clamp = ctx.Clamp
				CheckUnderflow(&result, &workctx, status)
				return Qfinalize(result, &workctx, status)
			}
			prec += MPD_RDIGITS
		}
	}
	result := qlog10Inner(a, &workctx, status, true)
	CheckUnderflow(&result, &workctx, status)
	return result
}

// coeffIsPow10 is mpd_coeff_ispow10().
func coeffIsPow10(c coefficient) bool { return c.isPow10() }
