#!/usr/bin/env python3
"""Records a virtual device and prints the wall time of each start and end of sound.

tap.py NODE [--sink]   prints lines "TIME start|end", with TIME in seconds since 1970.
The recordings of speech.py have exact silence between phrases, so the edges are exact to
the delay of the capture, about 20 ms.
"""
import subprocess, sys, time
import numpy as np

RATE, QUIET = 16000, 0.3
props = "node.dont-fallback=true node.dont-reconnect=true"
if "--sink" in sys.argv:
    props += " stream.capture.sink=true"
p = subprocess.Popen(["stdbuf", "-o0", "pw-record", "--target", sys.argv[1], "-P", "{ %s }" % props, "--rate", str(RATE),
                      "--channels", "1", "--format", "s16", "--raw", "--latency", "20ms", "-"], stdout=subprocess.PIPE)
sound, last = False, 0.0
try:
    while b := p.stdout.read1(65536):
        now = time.time()
        x = np.abs(np.frombuffer(b[: len(b) // 2 * 2], np.int16).astype(int))
        loud = np.flatnonzero(x > 2)
        if len(loud):
            last = now - (len(x) - loud[-1]) / RATE
            if not sound:
                sound = True
                print(f"{now - (len(x) - loud[0]) / RATE:.3f} start", flush=True)
        elif sound and now - last > QUIET:
            sound = False
            print(f"{last:.3f} end", flush=True)
finally:
    p.terminate()
