import os, sys, tempfile
sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
from worker import exectools


def test_path_contains(tmp=None):
    d = tempfile.mkdtemp()
    exectools.WORKSPACE = d
    base = os.path.realpath(d)

    # in-workspace paths resolve inside the sandbox
    p = exectools._path("sub/ok.txt")
    assert p == base or p.startswith(base + os.sep), p

    # traversal escape is blocked
    for bad in ("../../etc/passwd", "../outside.txt", "/etc/passwd", "a/../../b"):
        try:
            exectools._path(bad)
            assert False, f"escape not blocked: {bad}"
        except ValueError:
            pass


if __name__ == "__main__":
    test_path_contains()
    print("ok")
