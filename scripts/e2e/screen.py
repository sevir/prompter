#!/usr/bin/env python3
"""Watches a rectangle of an X display and prints when bright text appears and goes.

screen.py DISPLAY X Y W H   prints "TIME PIXELS" at each change of the number of bright
pixels by more than 40. 25 frames per second.
"""
import subprocess, sys, time
import numpy as np

d, x, y, w, h = sys.argv[1], *map(int, sys.argv[2:6])
p = subprocess.Popen(["ffmpeg", "-loglevel", "error", "-f", "x11grab", "-draw_mouse", "0", "-framerate", "25", "-video_size", f"{w}x{h}",
                      "-i", f"{d}+{x},{y}", "-f", "rawvideo", "-pix_fmt", "gray", "-"], stdout=subprocess.PIPE)
last = -1000
try:
    while len(b := p.stdout.read(w * h)) == w * h:
        n = int((np.frombuffer(b, np.uint8) > 200).sum())
        if abs(n - last) > 40:
            print(f"{time.time():.3f} {n}", flush=True)
            last = n
finally:
    p.terminate()
