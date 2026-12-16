// Code generated from CPython 3.14.6 Modules/expat byte-type and name tables.
// The tables are part of a Go translation of expat 2.8.1; see COPYING.

// The notice of Modules/expat/asciitab.h, iasciitab.h, latin1tab.h, utf8tab.h:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 1997-2000 Thai Open Source Software Center Ltd
//    Copyright (c) 2000      Clark Cooper <coopercc@users.sourceforge.net>
//    Copyright (c) 2002      Fred L. Drake, Jr. <fdrake@users.sourceforge.net>
//    Copyright (c) 2017      Sebastian Pipping <sebastian@pipping.org>
//    Licensed under the MIT license:
//
//    Permission is  hereby granted,  free of charge,  to any  person obtaining
//    a  copy  of  this  software   and  associated  documentation  files  (the
//    "Software"),  to  deal in  the  Software  without restriction,  including
//    without  limitation the  rights  to use,  copy,  modify, merge,  publish,
//    distribute, sublicense, and/or sell copies of the Software, and to permit
//    persons  to whom  the Software  is  furnished to  do so,  subject to  the
//    following conditions:
//
//    The above copyright  notice and this permission notice  shall be included
//    in all copies or substantial portions of the Software.
//
//    THE  SOFTWARE  IS  PROVIDED  "AS  IS",  WITHOUT  WARRANTY  OF  ANY  KIND,
//    EXPRESS  OR IMPLIED,  INCLUDING  BUT  NOT LIMITED  TO  THE WARRANTIES  OF
//    MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN
//    NO EVENT SHALL THE AUTHORS OR  COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
//    DAMAGES OR  OTHER LIABILITY, WHETHER  IN AN  ACTION OF CONTRACT,  TORT OR
//    OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE
//    USE OR OTHER DEALINGS IN THE SOFTWARE.

// The notice of Modules/expat/nametab.h:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 2000 Clark Cooper <coopercc@users.sourceforge.net>
//    Copyright (c) 2017 Sebastian Pipping <sebastian@pipping.org>
//    Licensed under the MIT license:
//
//    Permission is  hereby granted,  free of charge,  to any  person obtaining
//    a  copy  of  this  software   and  associated  documentation  files  (the
//    "Software"),  to  deal in  the  Software  without restriction,  including
//    without  limitation the  rights  to use,  copy,  modify, merge,  publish,
//    distribute, sublicense, and/or sell copies of the Software, and to permit
//    persons  to whom  the Software  is  furnished to  do so,  subject to  the
//    following conditions:
//
//    The above copyright  notice and this permission notice  shall be included
//    in all copies or substantial portions of the Software.
//
//    THE  SOFTWARE  IS  PROVIDED  "AS  IS",  WITHOUT  WARRANTY  OF  ANY  KIND,
//    EXPRESS  OR IMPLIED,  INCLUDING  BUT  NOT LIMITED  TO  THE WARRANTIES  OF
//    MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN
//    NO EVENT SHALL THE AUTHORS OR  COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
//    DAMAGES OR  OTHER LIABILITY, WHETHER  IN AN  ACTION OF CONTRACT,  TORT OR
//    OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE
//    USE OR OTHER DEALINGS IN THE SOFTWARE.

package expat

const (
	BT_NONXML   = byteType(0)
	BT_MALFORM  = 1
	BT_LT       = 2
	BT_AMP      = 3
	BT_RSQB     = 4
	BT_LEAD2    = 5
	BT_LEAD3    = 6
	BT_LEAD4    = 7
	BT_TRAIL    = 8
	BT_CR       = 9
	BT_LF       = 10
	BT_GT       = 11
	BT_QUOT     = 12
	BT_APOS     = 13
	BT_EQUALS   = 14
	BT_QUEST    = 15
	BT_EXCL     = 16
	BT_SOL      = 17
	BT_SEMI     = 18
	BT_NUM      = 19
	BT_LSQB     = 20
	BT_S        = 21
	BT_NMSTRT   = 22
	BT_COLON    = 23
	BT_HEX      = 24
	BT_DIGIT    = 25
	BT_NAME     = 26
	BT_MINUS    = 27
	BT_OTHER    = 28
	BT_NONASCII = 29
	BT_PERCNT   = 30
	BT_LPAR     = 31
	BT_RPAR     = 32
	BT_AST      = 33
	BT_PLUS     = 34
	BT_COMMA    = 35
	BT_VERBAR   = 36
)

var asciiTypes = [...]byte{
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 21, 10, 0, 0, 9, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	21, 16, 12, 19, 28, 30, 3, 13,
	31, 32, 33, 34, 35, 27, 26, 17,
	25, 25, 25, 25, 25, 25, 25, 25,
	25, 25, 23, 18, 2, 14, 11, 15,
	28, 24, 24, 24, 24, 24, 24, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 20, 28, 4, 28, 22,
	28, 24, 24, 24, 24, 24, 24, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 28, 36, 28, 28, 28,
}

var iasciiTypes = [...]byte{
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 21, 10, 0, 0, 21, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	21, 16, 12, 19, 28, 30, 3, 13,
	31, 32, 33, 34, 35, 27, 26, 17,
	25, 25, 25, 25, 25, 25, 25, 25,
	25, 25, 23, 18, 2, 14, 11, 15,
	28, 24, 24, 24, 24, 24, 24, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 20, 28, 4, 28, 22,
	28, 24, 24, 24, 24, 24, 24, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 28, 36, 28, 28, 28,
}

var latin1Types = [...]byte{
	28, 28, 28, 28, 28, 28, 28, 28,
	28, 28, 28, 28, 28, 28, 28, 28,
	28, 28, 28, 28, 28, 28, 28, 28,
	28, 28, 28, 28, 28, 28, 28, 28,
	28, 28, 28, 28, 28, 28, 28, 28,
	28, 28, 22, 28, 28, 28, 28, 28,
	28, 28, 28, 28, 28, 22, 28, 26,
	28, 28, 22, 28, 28, 28, 28, 28,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 22, 22, 22, 22, 28,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 22, 22, 22, 22, 22,
	22, 22, 22, 22, 22, 22, 22, 28,
	22, 22, 22, 22, 22, 22, 22, 22,
}

var utf8Types = [...]byte{
	8, 8, 8, 8, 8, 8, 8, 8,
	8, 8, 8, 8, 8, 8, 8, 8,
	8, 8, 8, 8, 8, 8, 8, 8,
	8, 8, 8, 8, 8, 8, 8, 8,
	8, 8, 8, 8, 8, 8, 8, 8,
	8, 8, 8, 8, 8, 8, 8, 8,
	8, 8, 8, 8, 8, 8, 8, 8,
	8, 8, 8, 8, 8, 8, 8, 8,
	5, 5, 5, 5, 5, 5, 5, 5,
	5, 5, 5, 5, 5, 5, 5, 5,
	5, 5, 5, 5, 5, 5, 5, 5,
	5, 5, 5, 5, 5, 5, 5, 5,
	6, 6, 6, 6, 6, 6, 6, 6,
	6, 6, 6, 6, 6, 6, 6, 6,
	7, 7, 7, 7, 7, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 1, 1,
}

var namingBitmap = [...]uint32{
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff,
	0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0x00000000, 0x04000000,
	0x87fffffe, 0x07fffffe, 0x00000000, 0x00000000, 0xff7fffff, 0xff7fffff,
	0xffffffff, 0x7ff3ffff, 0xfffffdfe, 0x7fffffff, 0xffffffff, 0xffffffff,
	0xffffe00f, 0xfc31ffff, 0x00ffffff, 0x00000000, 0xffff0000, 0xffffffff,
	0xffffffff, 0xf80001ff, 0x00000003, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0xffffd740, 0xfffffffb, 0x547f7fff, 0x000ffffd,
	0xffffdffe, 0xffffffff, 0xdffeffff, 0xffffffff, 0xffff0003, 0xffffffff,
	0xffff199f, 0x033fcfff, 0x00000000, 0xfffe0000, 0x027fffff, 0xfffffffe,
	0x0000007f, 0x00000000, 0xffff0000, 0x000707ff, 0x00000000, 0x07fffffe,
	0x000007fe, 0xfffe0000, 0xffffffff, 0x7cffffff, 0x002f7fff, 0x00000060,
	0xffffffe0, 0x23ffffff, 0xff000000, 0x00000003, 0xfff99fe0, 0x03c5fdff,
	0xb0000000, 0x00030003, 0xfff987e0, 0x036dfdff, 0x5e000000, 0x001c0000,
	0xfffbafe0, 0x23edfdff, 0x00000000, 0x00000001, 0xfff99fe0, 0x23cdfdff,
	0xb0000000, 0x00000003, 0xd63dc7e0, 0x03bfc718, 0x00000000, 0x00000000,
	0xfffddfe0, 0x03effdff, 0x00000000, 0x00000003, 0xfffddfe0, 0x03effdff,
	0x40000000, 0x00000003, 0xfffddfe0, 0x03fffdff, 0x00000000, 0x00000003,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0xfffffffe, 0x000d7fff,
	0x0000003f, 0x00000000, 0xfef02596, 0x200d6cae, 0x0000001f, 0x00000000,
	0x00000000, 0x00000000, 0xfffffeff, 0x000003ff, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0xffffffff, 0xffff003f, 0x007fffff, 0x0007daed, 0x50000000,
	0x82315001, 0x002c62ab, 0x40000000, 0xf580c900, 0x00000007, 0x02010800,
	0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0x0fffffff, 0xffffffff,
	0xffffffff, 0x03ffffff, 0x3f3fffff, 0xffffffff, 0xaaff3f3f, 0x3fffffff,
	0xffffffff, 0x5fdfffff, 0x0fcf1fdc, 0x1fdc1fff, 0x00000000, 0x00004c40,
	0x00000000, 0x00000000, 0x00000007, 0x00000000, 0x00000000, 0x00000000,
	0x00000080, 0x000003fe, 0xfffffffe, 0xffffffff, 0x001fffff, 0xfffffffe,
	0xffffffff, 0x07ffffff, 0xffffffe0, 0x00001fff, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0xffffffff, 0xffffffff,
	0xffffffff, 0xffffffff, 0xffffffff, 0x0000003f, 0x00000000, 0x00000000,
	0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0x0000000f,
	0x00000000, 0x00000000, 0x00000000, 0x07ff6000, 0x87fffffe, 0x07fffffe,
	0x00000000, 0x00800000, 0xff7fffff, 0xff7fffff, 0x00ffffff, 0x00000000,
	0xffff0000, 0xffffffff, 0xffffffff, 0xf80001ff, 0x00030003, 0x00000000,
	0xffffffff, 0xffffffff, 0x0000003f, 0x00000003, 0xffffd7c0, 0xfffffffb,
	0x547f7fff, 0x000ffffd, 0xffffdffe, 0xffffffff, 0xdffeffff, 0xffffffff,
	0xffff007b, 0xffffffff, 0xffff199f, 0x033fcfff, 0x00000000, 0xfffe0000,
	0x027fffff, 0xfffffffe, 0xfffe007f, 0xbbfffffb, 0xffff0016, 0x000707ff,
	0x00000000, 0x07fffffe, 0x0007ffff, 0xffff03ff, 0xffffffff, 0x7cffffff,
	0xffef7fff, 0x03ff3dff, 0xffffffee, 0xf3ffffff, 0xff1e3fff, 0x0000ffcf,
	0xfff99fee, 0xd3c5fdff, 0xb080399f, 0x0003ffcf, 0xfff987e4, 0xd36dfdff,
	0x5e003987, 0x001fffc0, 0xfffbafee, 0xf3edfdff, 0x00003bbf, 0x0000ffc1,
	0xfff99fee, 0xf3cdfdff, 0xb0c0398f, 0x0000ffc3, 0xd63dc7ec, 0xc3bfc718,
	0x00803dc7, 0x0000ff80, 0xfffddfee, 0xc3effdff, 0x00603ddf, 0x0000ffc3,
	0xfffddfec, 0xc3effdff, 0x40603ddf, 0x0000ffc3, 0xfffddfec, 0xc3fffdff,
	0x00803dcf, 0x0000ffc3, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0xfffffffe, 0x07ff7fff, 0x03ff7fff, 0x00000000, 0xfef02596, 0x3bff6cae,
	0x03ff3f5f, 0x00000000, 0x03000000, 0xc2a003ff, 0xfffffeff, 0xfffe03ff,
	0xfebf0fdf, 0x02fe3fff, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x1fff0000, 0x00000002,
	0x000000a0, 0x003efffe, 0xfffffffe, 0xffffffff, 0x661fffff, 0xfffffffe,
	0xffffffff, 0x77ffffff,
}

var nmstrtPages = [...]uint32{
	0x00000002, 0x00000003, 0x00000004, 0x00000005, 0x00000006, 0x00000007, 0x00000008, 0x00000000,
	0x00000000, 0x00000009, 0x0000000a, 0x0000000b, 0x0000000c, 0x0000000d, 0x0000000e, 0x0000000f,
	0x00000010, 0x00000011, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000012, 0x00000013,
	0x00000000, 0x00000014, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000015, 0x00000016, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000017,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000018,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
}

var namePages = [...]uint32{
	0x00000019, 0x00000003, 0x0000001a, 0x0000001b, 0x0000001c, 0x0000001d, 0x0000001e, 0x00000000,
	0x00000000, 0x0000001f, 0x00000020, 0x00000021, 0x00000022, 0x00000023, 0x00000024, 0x00000025,
	0x00000010, 0x00000011, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000012, 0x00000013,
	0x00000026, 0x00000014, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000027, 0x00000016, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000017,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001,
	0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000001, 0x00000018,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
	0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000,
}
