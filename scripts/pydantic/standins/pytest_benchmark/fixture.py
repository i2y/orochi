class BenchmarkFixture:
    disabled = True

    def __init__(self):
        self.extra_info = {}

    def __call__(self, function, *args, **kwargs):
        return function(*args, **kwargs)

    def pedantic(self, target, args=(), kwargs=None, setup=None, rounds=1, warmup_rounds=0, iterations=1):
        if setup is not None:
            made = setup()
            if made is not None:
                args, kwargs = made
        return target(*args, **(kwargs or {}))
