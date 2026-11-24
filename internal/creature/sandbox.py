"""Runs one untrusted parser over many texts inside a creature Sprite.

Runs as root. Reads a job from stdin, prints one JSON result. Each text gets a
fresh sealed space: no network, no other processes, empty temp folders, the
Sprite control socket hidden, and a user with no privileges.
"""
import base64
import json
import os
import resource
import signal
import subprocess
import sys
import tempfile
import time

# Runs inside the new namespaces, still as root, then drops to nobody for good.
SEAL = r"""
set -e
mount -t proc proc /proc
for d in /.sprite /home /root /run /var/tmp /dev/shm /dev/mqueue /mnt /srv /var/lib/docker; do
  if [ -d "$d" ]; then mount -t tmpfs -o size=1m,mode=755 tmpfs "$d"; fi
done
mount -t tmpfs -o size=8m,mode=1777,noexec,nosuid,nodev tmpfs /tmp
cd /tmp
exec setpriv --reuid=65534 --regid=65534 --clear-groups --no-new-privs --inh-caps=-all --bounding-set=-all \
  env -i PATH=/usr/bin:/bin HOME=/tmp LANG=C.UTF-8 "$1" -I -B -X utf8 "$2"
"""
NAMESPACES = ["unshare", "--net", "--mount", "--pid", "--ipc", "--uts", "--fork", "--kill-child"]
NOBODY = 65534


def limits():
    resource.setrlimit(resource.RLIMIT_AS, (512 << 20, 512 << 20))
    resource.setrlimit(resource.RLIMIT_FSIZE, (4 << 20, 4 << 20))
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
    resource.setrlimit(resource.RLIMIT_NOFILE, (64, 64))


def wait_until_empty():
    """Stops the job if any sandboxed process outlives its run."""
    for _ in range(100):
        if not any(is_nobody(pid) for pid in os.listdir("/proc") if pid.isdigit()):
            return
        time.sleep(0.02)
    raise RuntimeError("a sandboxed process survived")


def is_nobody(pid):
    try:
        return os.stat("/proc/" + pid).st_uid == NOBODY
    except OSError:
        return False


def run(python, parser, text, timeout, cap):
    """Output goes to size-limited files, so a chatty parser cannot fill memory."""
    with tempfile.TemporaryFile() as out, tempfile.TemporaryFile() as err:
        p = subprocess.Popen(
            ["prlimit", "--nproc=32:32"] + NAMESPACES + ["sh", "-c", SEAL + "\n", "sh", python, parser],
            stdin=subprocess.PIPE, stdout=out, stderr=err, preexec_fn=limits, start_new_session=True)
        failure = ""
        try:
            p.communicate(text.encode(), timeout=timeout)
        except subprocess.TimeoutExpired:
            failure = "timeout"
        finally:
            # Dropping privileges cancels --kill-child. Killing the group kills
            # the namespace's first process, which takes everything in it down.
            try:
                os.killpg(p.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            p.wait()
        wait_until_empty()
        size = out.seek(0, 2)
        out.seek(0)
        err.seek(0)
        if not failure and size > cap:
            failure = "output_too_big"
        elif not failure and p.returncode:
            failure = "crash"
        return {"stdout": base64.b64encode(out.read(cap)).decode(),
                "stderr": base64.b64encode(err.read(4096)).decode(),
                "failure": failure}


def main():
    job = json.load(sys.stdin)
    os.makedirs("/opt/finch", mode=0o755, exist_ok=True)
    with tempfile.TemporaryDirectory(dir="/opt/finch") as work:
        os.chmod(work, 0o755)
        print(json.dumps(evaluate(job, work)))


def evaluate(job, work):

    def save(name, code):
        path = os.path.join(work, name)
        with open(path, "w") as f:
            f.write(code)
        os.chmod(path, 0o444)
        return path

    python = os.path.realpath("/usr/bin/python3")
    # Refuse to run anything unless the seal really holds.
    check = run(python, save("check.py", job["check"]), "", 10, 4096)
    if check["failure"] or base64.b64decode(check["stdout"]).strip() != b"sealed":
        return {"error": "sandbox check failed", "check": check}
    parser = save("parser.py", job["parser"])
    results = [run(python, parser, t, job["timeout"], job["cap"]) for t in job["texts"]]
    return {"results": results}


main()
