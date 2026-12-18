// Translates numpy/_core/src/multiarray/array_method.c of NumPy 2.5.5:
// the ArrayMethod and BoundArrayMethod objects and their creation from a
// spec. The Python methods of BoundArrayMethod (_resolve_descriptors,
// _simple_strided_call) are not translated yet.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// The slot numbers of PyArrayMethod_Spec (dtype_api.h).
const (
	_NPY_METH_resolve_descriptors_with_scalars = 1
	NPY_METH_resolve_descriptors               = 2
	NPY_METH_get_loop                          = 3
	NPY_METH_get_reduction_initial             = 4
	/* specific loops for constructions/default get_loop: */
	NPY_METH_strided_loop              = 5
	NPY_METH_contiguous_loop           = 6
	NPY_METH_unaligned_strided_loop    = 7
	NPY_METH_unaligned_contiguous_loop = 8
	NPY_METH_contiguous_indexed_loop   = 9
	_NPY_METH_static_data              = 10
)

// _NPY_METH_IS_CAST marks casts (array_method.h, private flag).
const _NPY_METH_IS_CAST NPY_ARRAYMETHOD_FLAGS = 1 << 18

// PyType_Slot is a slot of a spec (C's PyType_Slot): Pfunc holds a Go
// func value of the slot's type, or nil.
type PyType_Slot struct {
	Slot  int
	Pfunc any
}

// PyArrayMethod_Spec (dtype_api.h). orochi: Slots ends at its length,
// not at a {0, NULL} entry.
type PyArrayMethod_Spec struct {
	Name    string
	Nin     int
	Nout    int
	Casting NPY_CASTING
	Flags   NPY_ARRAYMETHOD_FLAGS
	Dtypes  []*PyArray_DTypeMeta
	Slots   []PyType_Slot
}

var (
	PyArrayMethod_Type      vm.TypeObject
	PyBoundArrayMethod_Type vm.TypeObject
)

// default_resolve_descriptors is the default resolve_descriptors.
func default_resolve_descriptors(ts *vm.ThreadState,
	method *PyArrayMethodObject,
	dtypes []*PyArray_DTypeMeta,
	input_descrs []*PyArray_Descr,
	output_descrs []*PyArray_Descr,
	view_offset *npy_intp) NPY_CASTING {
	nin := method.Nin
	nout := method.Nout

	for i := 0; i < nin+nout; i++ {
		dtype := dtypes[i]
		if input_descrs[i] != nil {
			output_descrs[i] = NPY_DT_CALL_ensure_canonical(ts, input_descrs[i])
		} else {
			output_descrs[i] = NPY_DT_CALL_default_descr(ts, dtype)
		}
		if output_descrs[i] == nil {
			goto fail
		}
	}
	/*
	 * If we relax the requirement for specifying all `dtypes` (e.g. allow
	 * abstract ones or unspecified outputs).  We can use the common-dtype
	 * operation to provide a default here.
	 */
	if method.Casting == NPY_NO_CASTING && method.Flags&_NPY_METH_IS_CAST != 0 {
		/*
		 * By (current) definition no-casting should imply viewable.  This
		 * is currently indicated for example for object to object cast.
		 */
		*view_offset = 0
	}
	return method.Casting

fail:
	for i := 0; i < nin+nout; i++ {
		output_descrs[i] = nil
	}
	return -1
}

func is_contiguous(strides []npy_intp, descriptors []*PyArray_Descr, nargs int) bool {
	for i := 0; i < nargs; i++ {
		if strides[i] != npy_intp(descriptors[i].Elsize) {
			return false
		}
	}
	return true
}

// npy_default_get_strided_loop is the default method to fetch the
// correct loop for a cast or ufunc.
func npy_default_get_strided_loop(ts *vm.ThreadState,
	context *PyArrayMethod_Context,
	aligned, move_references int, strides []npy_intp,
	out_loop *PyArrayMethod_StridedLoop, out_transferdata *NpyAuxData,
	flags *NPY_ARRAYMETHOD_FLAGS) int {
	descrs := context.Descriptors
	meth := context.Method
	*flags = meth.Flags & NPY_METH_RUNTIME_FLAGS
	*out_transferdata = nil

	nargs := meth.Nin + meth.Nout
	if aligned != 0 {
		if meth.ContiguousLoop == nil || !is_contiguous(strides, descrs, nargs) {
			*out_loop = meth.StridedLoop
			return 0
		}
		*out_loop = meth.ContiguousLoop
	} else {
		if meth.UnalignedContiguousLoop == nil || !is_contiguous(strides, descrs, nargs) {
			*out_loop = meth.UnalignedStridedLoop
			return 0
		}
		*out_loop = meth.UnalignedContiguousLoop
	}
	return 0
}

// validate_spec validates that the input is usable to create a new
// ArrayMethod.
func validate_spec(ts *vm.ThreadState, spec *PyArrayMethod_Spec) int {
	nargs := spec.Nin + spec.Nout
	/* Check the passed spec for invalid fields/values */
	if spec.Nin < 0 || spec.Nout < 0 || nargs > NPY_MAXARGS {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"ArrayMethod inputs and outputs must be greater zero and "+
				"not exceed %d. (method: %s)", NPY_MAXARGS, spec.Name)
		return -1
	}
	switch spec.Casting {
	case NPY_NO_CASTING, NPY_EQUIV_CASTING, NPY_SAFE_CASTING, NPY_SAME_KIND_CASTING, NPY_UNSAFE_CASTING,
		NPY_NO_CASTING | NPY_SAME_VALUE_CASTING_FLAG,
		NPY_EQUIV_CASTING | NPY_SAME_VALUE_CASTING_FLAG,
		NPY_SAFE_CASTING | NPY_SAME_VALUE_CASTING_FLAG,
		NPY_SAME_KIND_CASTING | NPY_SAME_VALUE_CASTING_FLAG,
		NPY_UNSAFE_CASTING | NPY_SAME_VALUE_CASTING_FLAG:
	default:
		if spec.Casting != -1 {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"ArrayMethod has invalid casting `%d`. (method: %s)",
				int(spec.Casting), spec.Name)
			return -1
		}
	}

	for i := 0; i < nargs; i++ {
		if spec.Dtypes[i] == nil {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"ArrayMethod must provide all input and output DTypes. "+
					"(method: %s)", spec.Name)
			return -1
		}
	}
	return 0
}

// fill_arraymethod_from_slots initializes a new BoundArrayMethodObject
// from slots.
func fill_arraymethod_from_slots(ts *vm.ThreadState,
	res *PyBoundArrayMethodObject, spec *PyArrayMethod_Spec, private int) int {
	meth := res.Method

	/* Set the defaults */
	meth.GetStridedLoop = npy_default_get_strided_loop
	meth.ResolveDescriptors = default_resolve_descriptors
	meth.GetReductionInitial = nil /* no initial/identity by default */
	isDefaultResolve, isDefaultGetLoop := true, true

	/* Fill in the slots passed by the user */
	for _, slot := range spec.Slots {
		if slot.Slot == 0 {
			break
		}
		switch slot.Slot {
		case _NPY_METH_resolve_descriptors_with_scalars:
			if private == 0 {
				vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
					"the _NPY_METH_resolve_descriptors_with_scalars "+
						"slot private due to uncertainty about the best "+
						"signature (see gh-24915)")
				return -1
			}
			meth.ResolveDescriptorsWithScalars, _ = slot.Pfunc.(PyArrayMethod_ResolveDescriptorsWithScalar)
			continue
		case NPY_METH_resolve_descriptors:
			meth.ResolveDescriptors, _ = slot.Pfunc.(PyArrayMethod_ResolveDescriptors)
			isDefaultResolve = false
			continue
		case NPY_METH_get_loop:
			meth.GetStridedLoop, _ = slot.Pfunc.(PyArrayMethod_GetLoop)
			isDefaultGetLoop = false
			continue
		/* "Typical" loops, supported used by the default `get_loop` */
		case NPY_METH_strided_loop:
			meth.StridedLoop, _ = slot.Pfunc.(PyArrayMethod_StridedLoop)
			continue
		case NPY_METH_contiguous_loop:
			meth.ContiguousLoop, _ = slot.Pfunc.(PyArrayMethod_StridedLoop)
			continue
		case NPY_METH_unaligned_strided_loop:
			meth.UnalignedStridedLoop, _ = slot.Pfunc.(PyArrayMethod_StridedLoop)
			continue
		case NPY_METH_unaligned_contiguous_loop:
			meth.UnalignedContiguousLoop, _ = slot.Pfunc.(PyArrayMethod_StridedLoop)
			continue
		case NPY_METH_get_reduction_initial:
			meth.GetReductionInitial, _ = slot.Pfunc.(PyArrayMethod_GetReductionInitial)
			continue
		case NPY_METH_contiguous_indexed_loop:
			meth.ContiguousIndexedLoop, _ = slot.Pfunc.(PyArrayMethod_StridedLoop)
			continue
		case _NPY_METH_static_data:
			meth.StaticData = slot.Pfunc
			continue
		}
		vm.PyErr_Format(ts, vm.PyExc_RuntimeError,
			"invalid slot number %d to ArrayMethod: %s",
			slot.Slot, spec.Name)
		return -1
	}

	/* Check whether the slots are valid: */
	if isDefaultResolve {
		if spec.Casting == -1 {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"Cannot set casting to -1 (invalid) when not providing "+
					"the default `resolve_descriptors` function. "+
					"(method: %s)", spec.Name)
			return -1
		}
		for i := 0; i < meth.Nin+meth.Nout; i++ {
			if res.Dtypes[i] == nil {
				if i < meth.Nin {
					vm.PyErr_Format(ts, vm.PyExc_TypeError,
						"All input DTypes must be specified when using "+
							"the default `resolve_descriptors` function. "+
							"(method: %s)", spec.Name)
					return -1
				} else if meth.Nin == 0 {
					vm.PyErr_Format(ts, vm.PyExc_TypeError,
						"Must specify output DTypes or use custom "+
							"`resolve_descriptors` when there are no inputs. "+
							"(method: %s)", spec.Name)
					return -1
				}
			}
			if i >= meth.Nin && NPY_DT_is_parametric(res.Dtypes[i]) {
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"must provide a `resolve_descriptors` function if any "+
						"output DType is parametric. (method: %s)",
					spec.Name)
				return -1
			}
		}
	}
	if !isDefaultGetLoop {
		/* Do not check the actual loop fields. */
		return 0
	}

	/* Check whether the provided loops make sense. */
	if meth.Flags&NPY_METH_SUPPORTS_UNALIGNED != 0 {
		if meth.UnalignedStridedLoop == nil {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"Must provide unaligned strided inner loop when using "+
					"NPY_METH_SUPPORTS_UNALIGNED flag (in method: %s)",
				spec.Name)
			return -1
		}
	} else {
		if meth.UnalignedStridedLoop != nil {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"Must not provide unaligned strided inner loop when not "+
					"using NPY_METH_SUPPORTS_UNALIGNED flag (in method: %s)",
				spec.Name)
			return -1
		}
	}
	/* Fill in the blanks: */
	if meth.UnalignedContiguousLoop == nil {
		meth.UnalignedContiguousLoop = meth.UnalignedStridedLoop
	}
	if meth.StridedLoop == nil {
		meth.StridedLoop = meth.UnalignedStridedLoop
	}
	if meth.ContiguousLoop == nil {
		meth.ContiguousLoop = meth.StridedLoop
	}

	if meth.StridedLoop == nil {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"Must provide a strided inner loop function. (method: %s)",
			spec.Name)
		return -1
	}

	return 0
}

// PyArrayMethod_FromSpec_int creates a new ArrayMethod from a spec; if
// private is set, private slots are allowed.
func PyArrayMethod_FromSpec_int(ts *vm.ThreadState, spec *PyArrayMethod_Spec, private int) *PyBoundArrayMethodObject {
	nargs := spec.Nin + spec.Nout

	if spec.Name == "" {
		spec.Name = "<unknown>"
	}

	if validate_spec(ts, spec) < 0 {
		return nil
	}

	res := &PyBoundArrayMethodObject{Object: vm.Object{ObType: &PyBoundArrayMethod_Type}}
	res.Dtypes = make([]*PyArray_DTypeMeta, nargs)
	copy(res.Dtypes, spec.Dtypes[:nargs])

	res.Method = &PyArrayMethodObject{Object: vm.Object{ObType: &PyArrayMethod_Type}}
	res.Method.Nin = spec.Nin
	res.Method.Nout = spec.Nout
	res.Method.Flags = spec.Flags
	res.Method.Casting = spec.Casting
	if fill_arraymethod_from_slots(ts, res, spec, private) < 0 {
		return nil
	}

	res.Method.Name = spec.Name
	return res
}

func boundarraymethod_repr(ts *vm.ThreadState, op vm.Value) vm.Value {
	self := vm.ObjectOf[PyBoundArrayMethodObject](op)
	nargs := self.Method.Nin + self.Method.Nout
	dtypes := PyArray_TupleFromDTypes(self.Dtypes[:nargs])
	return vm.PyUnicode_FromFormat(ts, "<np._BoundArrayMethod `%s` for dtypes %S>",
		self.Method.Name, dtypes)
}

// PyArray_TupleFromDTypes is PyArray_TupleFromItems for DTypes, with
// NULL entries as None (make_null_none).
func PyArray_TupleFromDTypes(dtypes []*PyArray_DTypeMeta) vm.Value {
	items := make([]vm.Value, len(dtypes))
	for i, d := range dtypes {
		if d == nil {
			items[i] = vm.Py_None
		} else {
			items[i] = vm.ValueOf(d)
		}
	}
	return vm.PyTuple_Pack(items...)
}

func initArrayMethodTypes() {
	PyArrayMethod_Type = vm.TypeObject{
		TpName:      "numpy._ArrayMethod",
		TpBasicsize: 8 * 25,
		TpFlags:     vm.Py_TPFLAGS_DEFAULT,
	}
	vm.SetLayout(&PyArrayMethod_Type, vm.LayoutOf[PyArrayMethodObject](0))
	vm.RegisterStaticType(&PyArrayMethod_Type)
	PyBoundArrayMethod_Type = vm.TypeObject{
		TpName:      "numpy._BoundArrayMethod",
		TpBasicsize: 8 * 4,
		TpRepr:      boundarraymethod_repr,
		TpFlags:     vm.Py_TPFLAGS_DEFAULT,
	}
	vm.SetLayout(&PyBoundArrayMethod_Type, vm.LayoutOf[PyBoundArrayMethodObject](0))
	vm.RegisterStaticType(&PyBoundArrayMethod_Type)
}
