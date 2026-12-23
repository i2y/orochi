package wsgi

import (
	"github.com/i2y/orochi/internal/vm"
)

var workerType, inputType, startResponseType, writeType vm.TypeObject

// host marks the layouts of the types: gc.get_referents does not look for
// Python objects in the requests that their instances refer to.
type host struct{}

func init() {
	const flags = vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_HAVE_GC | vm.Py_TPFLAGS_DISALLOW_INSTANTIATION
	workerType = vm.TypeObject{
		TpName:      "orochi._wsgi.Worker",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpMethods: []vm.PyMethodDef{
			{MlName: "start", MlMeth: vm.MethFastcall(workerStart), MlFlags: vm.METH_FASTCALL},
			{MlName: "run", MlMeth: vm.MethNoargs(workerRun), MlFlags: vm.METH_NOARGS},
			{MlName: "fail", MlMeth: vm.MethO(workerFail), MlFlags: vm.METH_O},
			{MlName: "log", MlMeth: vm.MethO(workerLog), MlFlags: vm.METH_O},
		},
	}
	vm.SetLayout(&workerType, vm.NewHostLayout[worker](host{}))
	inputType = vm.TypeObject{
		TpName:      "orochi._wsgi.Input",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpIter:      vm.PyObject_SelfIter,
		TpIternext:  inputNext,
		TpMethods: []vm.PyMethodDef{
			{MlName: "read", MlMeth: vm.MethFastcall(inputRead), MlFlags: vm.METH_FASTCALL},
			{MlName: "readline", MlMeth: vm.MethFastcall(inputReadline), MlFlags: vm.METH_FASTCALL},
			{MlName: "readlines", MlMeth: vm.MethFastcall(inputReadlines), MlFlags: vm.METH_FASTCALL},
		},
	}
	vm.SetLayout(&inputType, vm.NewHostLayout[inputObject](host{}))
	startResponseType = vm.TypeObject{
		TpName:      "orochi._wsgi.start_response",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpCall:      startResponse,
	}
	vm.SetLayout(&startResponseType, vm.NewHostLayout[callableObject](host{}))
	writeType = vm.TypeObject{
		TpName:      "orochi._wsgi.write",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpCall:      write,
	}
	vm.SetLayout(&writeType, vm.NewHostLayout[callableObject](host{}))
	for _, t := range []*vm.TypeObject{&workerType, &inputType, &startResponseType, &writeType} {
		vm.RegisterStaticType(t)
	}
}
