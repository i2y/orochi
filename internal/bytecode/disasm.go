package bytecode

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

func reprString(s string) string { return strconv.Quote(s) }

func reprConst(c Const) string {
	switch c.Kind {
	case ConstNone:
		return "None"
	case ConstEllipsis:
		return "..."
	case ConstBool:
		if c.Bool {
			return "True"
		}
		return "False"
	case ConstInt:
		if c.Big != nil {
			return c.Big.String()
		}
		return strconv.FormatInt(c.Int, 10)
	case ConstFloat:
		return strconv.FormatFloat(c.Float, 'g', -1, 64)
	case ConstComplex:
		return fmt.Sprintf("complex(%s, %s)", strconv.FormatFloat(c.Float, 'g', -1, 64), strconv.FormatFloat(c.Imag, 'g', -1, 64))
	case ConstStr:
		return reprString(c.Str)
	case ConstBytes:
		return "b" + reprString(c.Str)
	case ConstSlice:
		if len(c.Items) == 3 {
			return "slice(" + reprConst(c.Items[0]) + ", " + reprConst(c.Items[1]) + ", " + reprConst(c.Items[2]) + ")"
		}
	case ConstTuple, ConstFrozenset:
		items := make([]string, len(c.Items))
		for i, x := range c.Items {
			items[i] = reprConst(x)
		}
		if c.Kind == ConstTuple {
			if len(items) == 1 {
				return "(" + items[0] + ",)"
			}
			return "(" + strings.Join(items, ", ") + ")"
		}
		return "frozenset({" + strings.Join(items, ", ") + "})"
	case ConstCode:
		return fmt.Sprintf("<code %s>", c.Code.Name)
	}
	return "?"
}

func (co *Code) regName(r int32) string {
	if r == -1 {
		return "-"
	}
	if int(r) < len(co.LocalsPlusNames) {
		return fmt.Sprintf("r%d(%s)", r, co.LocalsPlusNames[r])
	}
	return fmt.Sprintf("r%d", r)
}

func (co *Code) operandText(kind OperandKind, v int32) string {
	switch kind {
	case OperandReg, OperandRegOpt:
		return co.regName(v)
	case OperandConst:
		if int(v) < len(co.Consts) {
			return reprConst(co.Consts[v])
		}
		return fmt.Sprintf("const[%d]", v)
	case OperandName:
		if int(v) < len(co.Names) {
			return co.Names[v]
		}
		return fmt.Sprintf("name[%d]", v)
	case OperandJump:
		return fmt.Sprintf("L%d", v)
	case OperandInt:
		return strconv.Itoa(int(v))
	}
	return ""
}

// Disassemble returns a readable listing of the instructions of co. It is
// intentionally explicit about operand meaning: readers should not have to
// remember whether an integer is a register, a constant, a name or a target.
func (co *Code) Disassemble() string {
	var b strings.Builder
	fmt.Fprintf(&b, "code %s (%s) line %d\n", co.QualName, co.Name, co.FirstLineNo)
	for pc, in := range co.Instrs {
		kinds := OperandKinds[in.Op]
		ops := make([]string, 0, 4)
		if in.Flags != 0 {
			ops = append(ops, fmt.Sprintf("flags=%d", in.Flags))
		}
		for i, kind := range kinds {
			var v int32
			var name byte
			switch i {
			case 0:
				v, name = in.A, 'A'
			case 1:
				v, name = in.B, 'B'
			case 2:
				v, name = in.C, 'C'
			}
			if kind != OperandNone {
				ops = append(ops, fmt.Sprintf("%c=%s", name, co.operandText(kind, v)))
			}
		}
		pos := Position{}
		if pc < len(co.Positions) {
			pos = co.Positions[pc]
		}
		fmt.Fprintf(&b, "%4d %-22s %-42s line %d\n", pc, in.Op.String(), strings.Join(ops, " "), pos.Line)
	}
	for i, h := range co.Handlers {
		fmt.Fprintf(&b, "handler %d: [%d,%d) -> L%d reg %s", i, h.Start, h.End, h.Target, co.regName(h.Reg))
		if h.Lasti {
			b.WriteString(" lasti")
		}
		b.WriteByte('\n')
	}
	return b.String()
}

var _ = big.NewInt
