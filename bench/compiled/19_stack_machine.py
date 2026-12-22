import time

PUSH = 0
LOAD = 1
STORE = 2
ADD = 3
SUB = 4
MUL = 5
MOD = 6
LESS = 7
JUMP = 8
JUMP_IF_ZERO = 9
HALT = 10


def execute(code: list[int], slots: int) -> tuple[list[int], int]:
    stack: list[int] = []
    variables = [0] * slots
    pc = 0
    steps = 0
    while True:
        op = code[pc]
        arg = code[pc + 1]
        pc += 2
        steps += 1
        if op == PUSH:
            stack.append(arg)
        elif op == LOAD:
            stack.append(variables[arg])
        elif op == STORE:
            variables[arg] = stack.pop()
        elif op == JUMP:
            pc = arg
        elif op == JUMP_IF_ZERO:
            if stack.pop() == 0:
                pc = arg
        elif op == HALT:
            return variables, steps
        else:
            b = stack.pop()
            a = stack.pop()
            if op == ADD:
                stack.append(a + b)
            elif op == SUB:
                stack.append(a - b)
            elif op == MUL:
                stack.append(a * b)
            elif op == MOD:
                stack.append(a % b)
            elif op == LESS:
                stack.append(1 if a < b else 0)
            else:
                raise ValueError(f"bad instruction {op}")


# i = 0; s = 1; while i < n: s = (s * 31 + i) % 65521; i = i + 1
def loop_program(n: int) -> list[int]:
    return [
        PUSH, 0, STORE, 0, PUSH, 1, STORE, 1,
        LOAD, 0, PUSH, n, LESS, 0, JUMP_IF_ZERO, 44,
        LOAD, 1, PUSH, 31, MUL, 0, LOAD, 0, ADD, 0, PUSH, 65521, MOD, 0, STORE, 1,
        LOAD, 0, PUSH, 1, ADD, 0, STORE, 0, JUMP, 8, HALT, 0,
        HALT, 0,
    ]  # fmt: skip


start = time.perf_counter()
result = execute(loop_program(80_000), 2)
elapsed = time.perf_counter() - start
if result != ([80000, 26494], 1_360_009):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
