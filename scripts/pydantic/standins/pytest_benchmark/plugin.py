import pytest

from .fixture import BenchmarkFixture


@pytest.fixture
def benchmark():
    return BenchmarkFixture()
