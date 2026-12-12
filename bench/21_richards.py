import time

# Standalone object-oriented Richards-style kernel benchmark. Like
# pyperformance's richards it simulates packets moving between work, handler
# and device tasks through linked queues, so the hot path is object creation,
# attribute access and method dispatch rather than arithmetic.

KIND_WORK = 1
KIND_DEVICE = 2
BUFSIZE = 4


class Packet:
    def __init__(self, ident, kind):
        self.link = None
        self.ident = ident
        self.kind = kind
        self.datum = 0
        self.data = [0] * BUFSIZE


def append_packet(head, packet):
    packet.link = None
    if head is None:
        return packet
    tail = head
    while tail.link is not None:
        tail = tail.link
    tail.link = packet
    return head


def pop_packet(task):
    packet = task.input
    if packet is not None:
        task.input = packet.link
        packet.link = None
    return packet


class Task:
    def __init__(self, ident, priority):
        self.ident = ident
        self.priority = priority
        self.input = None
        self.waiting = False

    def receive(self, packet):
        self.input = append_packet(self.input, packet)
        self.waiting = False

    def run(self):
        return True


class WorkTask(Task):
    def __init__(self, ident, priority, handlers, total):
        Task.__init__(self, ident, priority)
        self.handlers = handlers
        self.total = total
        self.next_ident = 0
        self.completed = 0

    def run(self):
        packet = pop_packet(self)
        if packet is not None:
            self.completed += 1
            return self.completed < self.total
        if self.next_ident < self.total:
            packet = Packet(self.next_ident, KIND_WORK)
            packet.datum = self.next_ident
            self.handlers[self.next_ident & 1].receive(packet)
            self.next_ident += 1
            return True
        self.waiting = True
        return self.completed < self.total


class HandlerTask(Task):
    def __init__(self, ident, priority, device, work):
        Task.__init__(self, ident, priority)
        self.device = device
        self.work = work
        self.count = 0

    def run(self):
        packet = pop_packet(self)
        if packet is None:
            self.waiting = True
            return True
        self.count += 1
        data = packet.data
        data[0] += packet.datum
        data[1] = (data[1] + self.count) & 0xffff
        data[2] ^= data[0] & 0xff
        data[3] = data[2] + data[1]
        if self.count & 3:
            self.work.receive(packet)
        else:
            packet.kind = KIND_DEVICE
            self.device.receive(packet)
        return True


class DeviceTask(Task):
    def __init__(self, ident, priority, work):
        Task.__init__(self, ident, priority)
        self.work = work
        self.count = 0

    def run(self):
        packet = pop_packet(self)
        if packet is None:
            self.waiting = True
            return True
        self.count += 1
        packet.datum = (packet.datum + packet.data[3] + self.count) & 0xffff
        packet.kind = KIND_WORK
        self.work.receive(packet)
        return True


def richards(total):
    work = WorkTask(1, 1, [], total)
    device_a = DeviceTask(5, 3, work)
    device_b = DeviceTask(6, 3, work)
    handler_a = HandlerTask(3, 2, device_a, work)
    handler_b = HandlerTask(4, 2, device_b, work)
    work.handlers = [handler_a, handler_b]
    tasks = [work, handler_a, handler_b, device_a, device_b]
    active = True
    guard = total * 12
    ticks = 0
    while active and ticks < guard:
        active = False
        for task in tasks:
            if task.run():
                active = True
        ticks += 1
    return work.completed + ticks


start = time.perf_counter()
answer = richards(40_000)
elapsed = time.perf_counter() - start
if answer <= 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
