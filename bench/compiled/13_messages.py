import time

IDLE = 0
READY = 1
WAITING = 2


class Packet:
    def __init__(self, link: "Packet | None", target: int, value: int) -> None:
        self.link = link
        self.target = target
        self.value = value
        self.hops = 0


class Task:
    def __init__(self, scheduler: "Scheduler", ident: int, priority: int) -> None:
        self.scheduler = scheduler
        self.ident = ident
        self.priority = priority
        self.queue: Packet | None = None
        self.state = IDLE
        self.runs = 0

    def append(self, packet: Packet) -> None:
        packet.link = None
        self.state = READY
        if self.queue is None:
            self.queue = packet
            return
        p = self.queue
        while p.link is not None:
            p = p.link
        p.link = packet

    def take(self) -> Packet | None:
        packet = self.queue
        if packet is not None:
            self.queue = packet.link
            packet.link = None
        if self.queue is None:
            self.state = IDLE
        return packet

    def step(self) -> None:
        self.runs += 1
        packet = self.take()
        if packet is not None:
            packet.hops += 1
            self.handle(packet)

    def handle(self, packet: Packet) -> None:
        raise NotImplementedError


class Worker(Task):
    def __init__(self, scheduler: "Scheduler", ident: int, priority: int, step: int) -> None:
        super().__init__(scheduler, ident, priority)
        self.step_by = step

    def handle(self, packet: Packet) -> None:
        packet.value = (packet.value * 31 + self.step_by) % 65521
        packet.target = (packet.target + self.step_by) % len(self.scheduler.tasks)
        self.scheduler.send(packet)


class Filter(Task):
    def __init__(self, scheduler: "Scheduler", ident: int, priority: int) -> None:
        super().__init__(scheduler, ident, priority)
        self.dropped = 0

    def handle(self, packet: Packet) -> None:
        if packet.value % 97 == 0:
            self.dropped += 1
            packet.value += 1
        packet.target = packet.value % len(self.scheduler.tasks)
        self.scheduler.send(packet)


class Device(Task):
    def __init__(self, scheduler: "Scheduler", ident: int, priority: int) -> None:
        super().__init__(scheduler, ident, priority)
        self.held: Packet | None = None
        self.total = 0

    def handle(self, packet: Packet) -> None:
        self.total += packet.value
        previous = self.held
        self.held = packet
        if previous is not None:
            previous.target = (self.ident + 1) % len(self.scheduler.tasks)
            self.scheduler.send(previous)


class Scheduler:
    def __init__(self) -> None:
        self.tasks: list[Task] = []
        self.sent = 0

    def add(self, task: Task) -> None:
        self.tasks.append(task)

    def send(self, packet: Packet) -> None:
        self.sent += 1
        self.tasks[packet.target].append(packet)

    def pick(self) -> Task | None:
        best = None
        for task in self.tasks:
            if task.state == READY and (best is None or task.priority > best.priority):
                best = task
        return best

    def run(self, steps: int) -> int:
        for n in range(steps):
            task = self.pick()
            if task is None:
                return n
            task.priority -= 1
            if task.priority < 0:
                task.priority = 10 + task.ident
            task.step()
        return steps


def simulate(steps: int) -> tuple[int, int, int, int]:
    scheduler = Scheduler()
    scheduler.add(Worker(scheduler, 0, 5, 1))
    scheduler.add(Filter(scheduler, 1, 9))
    scheduler.add(Device(scheduler, 2, 7))
    scheduler.add(Worker(scheduler, 3, 3, 2))
    scheduler.add(Device(scheduler, 4, 8))
    scheduler.add(Worker(scheduler, 5, 6, 5))
    for i in range(12):
        scheduler.send(Packet(None, i % 6, 1000 + 77 * i))
    done = scheduler.run(steps)
    runs = 0
    total = 0
    for task in scheduler.tasks:
        runs = runs * 7 % 1000003 + task.runs
        if isinstance(task, Device):
            total += task.total
    return done, scheduler.sent, runs, total


start = time.perf_counter()
result = simulate(150_000)
elapsed = time.perf_counter() - start
if result != (150_000, 150_010, 644_082, 2_458_576_482):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
