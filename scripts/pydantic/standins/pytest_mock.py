"""The fixture mocker of the package pytest_mock: patches that end with the test."""

from unittest import mock

import pytest


class _Patch:
    def __init__(self, started):
        self._started = started

    def _start(self, patcher):
        value = patcher.start()
        self._started.append(patcher)
        return value

    def __call__(self, *args, **kwargs):
        return self._start(mock.patch(*args, **kwargs))

    def object(self, *args, **kwargs):
        return self._start(mock.patch.object(*args, **kwargs))

    def dict(self, *args, **kwargs):
        return self._start(mock.patch.dict(*args, **kwargs))


class MockerFixture:
    Mock, MagicMock, ANY, call = mock.Mock, mock.MagicMock, mock.ANY, mock.call

    def __init__(self):
        self._started = []
        self.patch = _Patch(self._started)

    def stub(self, name=None):
        return mock.MagicMock(spec=lambda *args, **kwargs: None, name=name)

    def stopall(self):
        while self._started:
            self._started.pop().stop()


@pytest.fixture
def mocker():
    m = MockerFixture()
    yield m
    m.stopall()
