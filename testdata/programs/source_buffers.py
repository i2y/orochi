# compile(), eval() and exec() take their source from any object with the
# buffer protocol (_Py_SourceAsString of Python/pythonrun.c).
print(eval(memoryview(b"2*3")))
print(eval(memoryview(b"xx1+1")[2:]))
exec(memoryview(b"print('exec', 5)"))
code = compile(memoryview(b"a = 7\nprint(a)"), "<buf>", "exec")
exec(code)
print(code.co_filename)
for src in (memoryview(b"1\0"), memoryview(b""), memoryview(b"1 +")):
    try:
        print(repr(eval(src)))
    except SyntaxError as e:
        print(type(e).__name__, e)
for f, args in ((eval, ()), (exec, ()), (compile, ("<x>", "exec"))):
    try:
        f(object(), *args)
    except TypeError as e:
        print(f.__name__, e, e.__context__)
mv = memoryview(b"40+2")
print(eval(mv), mv.obj)
mv.release()
try:
    eval(mv)
except (TypeError, ValueError) as e:
    print(type(e).__name__, e, e.__context__)
# A coding cookie applies to bytes, as to a bytes object.
print(ascii(eval(memoryview("# coding: latin-1\n'\xe9'".encode("latin-1")))))
print(ascii(eval(memoryview("'\xe9'".encode("utf-8")))))
