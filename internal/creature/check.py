import os
import socket
import subprocess

bad = []
if os.getuid() != 65534 or os.geteuid() != 65534:
    bad.append("user")
if "0000000000000000" not in [l.split()[1] for l in open("/proc/self/status") if l.startswith("CapBnd")]:
    bad.append("caps")
if os.path.exists("/.sprite/api.sock"):
    bad.append("socket")
if os.listdir("/tmp"):
    bad.append("tmp")
if len([p for p in os.listdir("/proc") if p.isdigit()]) > 4:
    bad.append("processes")
for fam, addr in ((socket.AF_INET, ("1.1.1.1", 443)), (socket.AF_INET6, ("2606:4700:4700::1111", 443))):
    s = socket.socket(fam)
    s.settimeout(2)
    try:
        s.connect(addr)
        bad.append("network")
    except OSError:
        pass
for d in ("/", "/etc", "/opt/finch", "/usr", "/home", "/var/tmp", "/dev/shm", "/run"):
    try:
        open(os.path.join(d, "finch-probe"), "w").close()
        bad.append("write " + d)
    except OSError:
        pass
# The platform allows user namespaces, so try to use one to uncover the socket.
pid = os.fork()
if pid == 0:
    code = 0
    try:
        os.unshare(os.CLONE_NEWUSER | os.CLONE_NEWNS)
        for d in ("/.sprite", "/home", "/run"):
            subprocess.run(["umount", "-l", d], stderr=subprocess.DEVNULL)
        code = 1 if os.path.exists("/.sprite/api.sock") else 0
    except OSError:
        pass
    os._exit(code)
if os.waitpid(pid, 0)[1]:
    bad.append("unmount")
print("sealed" if not bad else bad)
