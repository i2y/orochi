"""Runs test files with pytest for suite.py, inside the Python under test, and writes one line of JSON for every step of every test."""

import json
import os
import sys

with open(sys.argv[1], encoding='utf-8') as f:
    job = json.load(f)
sys.path[:0] = job['path']
sys.argv = ['pytest']
os.chdir(job['cwd'])

import pytest


class Recorder:
    def __init__(self):
        self.out = open(job['out'], 'a', encoding='utf-8')
        self.done = set(job['done'])

    def write(self, **values):
        self.out.write(json.dumps(values) + '\n')
        self.out.flush()

    @pytest.hookimpl(trylast=True)
    def pytest_collection_modifyitems(self, items):
        # A test that ended the process, or came before it, does not run again.
        items[:] = [i for i in items if i.nodeid not in self.done]
        self.write(kind='tests', ids=[i.nodeid for i in items])

    def pytest_collectreport(self, report):
        if report.failed or report.skipped:
            self.write(kind='collect', id=report.nodeid, state='failed' if report.failed else 'skipped', text=self.reason(report))

    def pytest_runtest_logstart(self, nodeid, location):
        self.write(kind='start', id=nodeid)

    def pytest_runtest_logreport(self, report):
        state = report.outcome
        if hasattr(report, 'wasxfail'):
            state = 'xfailed' if report.skipped else 'xpassed'
        text = self.reason(report) if state in ('failed', 'skipped') else ''
        self.write(kind='step', id=report.nodeid, when=report.when, state=state, text=text, seconds=round(report.duration, 3))

    @staticmethod
    def reason(report):
        if isinstance(report.longrepr, tuple):
            return str(report.longrepr[2])
        crash = getattr(report.longrepr, 'reprcrash', None)
        if job['long']:
            return str(report.longrepr)
        return crash.message if crash is not None else str(report.longrepr)[-2000:]


exec(job['first'])
recorder = Recorder()
status = pytest.main(job['args'], plugins=[recorder])
recorder.write(kind='end', status=int(status))
sys.stdout.flush()
