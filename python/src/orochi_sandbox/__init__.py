"""Run Python code that you do not trust, such as the code of an AI agent.

    import orochi_sandbox

    orochi_sandbox.run("sum(range(10))").value    # 45

    def search(query: str) -> list[str]:
        "Search the documents."
        ...

    with orochi_sandbox.Sandbox(tools=[search], memory_mb=256, timeout=10) as box:
        r = box.run("import tools\\nlen(tools.search('gopher'))")
        r = await box.arun("...")    # the same in asyncio

The code runs in a process of its own, in the Python interpreter that this package brings along. It reaches no
file, host or program that you did not allow.
"""
from ._client import OrochiError, Result, Sandbox, arun, run

__all__ = ["OrochiError", "Result", "Sandbox", "arun", "run"]
