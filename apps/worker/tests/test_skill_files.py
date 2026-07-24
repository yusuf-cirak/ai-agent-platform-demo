import os, sys, tempfile
sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
from worker import exectools


def test_materialize_writes_and_contains():
    d = tempfile.mkdtemp()
    exectools.WORKSPACE = d
    base = os.path.realpath(d)

    # a nested skill file lands inside the sandbox with its content
    exectools.materialize_file("scripts/run.sh", "echo hi\n")
    dest = os.path.join(base, "scripts", "run.sh")
    assert os.path.isfile(dest)
    with open(dest) as f:
        assert f.read() == "echo hi\n"

    # traversal / absolute escapes are refused (exectools._path guard)
    for bad in ("../../etc/passwd", "/etc/passwd", "a/../../b"):
        try:
            exectools.materialize_file(bad, "x")
            assert False, f"escape not blocked: {bad}"
        except ValueError:
            pass


if __name__ == "__main__":
    test_materialize_writes_and_contains()
    print("ok")
