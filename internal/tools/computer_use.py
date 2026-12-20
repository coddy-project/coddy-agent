"""One JSON line on stdin, then EOF cancels. Return metadata and a JPEG."""
from contextlib import ExitStack
import json
from operator import eq
import os
import sys
from threading import Event, Thread
import time


def perform(gui, grab, args, cancelled=lambda: False, same_frame=eq):
    def check_cancelled():
        if cancelled():
            raise InterruptedError("computer_use cancelled")

    def input_call(fn, *args, **kwargs):
        check_cancelled()
        return fn(*args, **kwargs)

    def release(fn, *args, **kwargs):
        # A pointer in a fail-safe corner must not prevent releasing our input.
        failsafe = gui.FAILSAFE
        gui.FAILSAFE = False
        try:
            fn(*args, _pause=False, **kwargs)
        finally:
            gui.FAILSAFE = failsafe

    check_cancelled()
    width, height = gui.size()
    args = args.copy()

    def frame_size(width, height):
        scale = min(1, 1600 / max(width, height))
        return max(1, round(width * scale)), max(1, round(height * scale))

    left = top = 0
    w, h = frame_size(width, height)
    if "region" in args:
        region = args.pop("region")
        if (not isinstance(region, dict) or set(region) != {"x", "y", "width", "height"}
                or any(type(n) is not int for n in region.values())):
            raise ValueError("invalid region")
        x, y = region["x"], region["y"]
        end_x, end_y = x + region["width"], y + region["height"]
        if not (0 <= x < end_x <= w and 0 <= y < end_y <= h):
            raise ValueError("region outside full frame")
        left, top = x * width // w, y * height // h
        width = (end_x * width + w - 1) // w - left
        height = (end_y * height + h - 1) // h - top
        w, h = frame_size(width, height)

    def capture():
        screen = grab(bbox=(left, top, left + width, top + height)).convert("RGB")
        return screen if screen.size == (w, h) else screen.resize((w, h))

    def point(name, limit, actual):
        value = args.get(name)
        if type(value) is not int or not 0 <= value < limit:
            raise ValueError(f"{name} must be an integer in [0, {limit})")
        return (2 * value + 1) * actual // (2 * limit)

    def frame_coordinate(pixel, limit, actual):
        return (2 * pixel + 1) * limit // (2 * actual)

    action = args["action"]
    fields = {
        "screenshot": set(), "key": {"key"}, "type": {"text"},
        "move": {"x", "y"}, "click": {"x", "y"}, "right_click": {"x", "y"},
        "double_click": {"x", "y"}, "scroll": {"x", "y", "steps"},
        "drag": {"x", "y", "to_x", "to_y"}, "wait": {"timeout_ms"},
    }
    if action not in fields or set(args) != fields[action] | {"action"}:
        raise ValueError("invalid action or arguments for computer_use")
    previous = capture()
    check_cancelled()
    timeout = 450
    if action == "wait":
        timeout = args["timeout_ms"]
        if type(timeout) is not int or not 1 <= timeout <= 5000:
            raise ValueError("timeout_ms must be 1..5000")
    elif "x" in args:
        x, y = left + point("x", w, width), top + point("y", h, height)
        if action == "move":
            input_call(gui.moveTo, x, y)
        elif action == "drag":
            end_x = left + point("to_x", w, width)
            end_y = top + point("to_y", h, height)
            input_call(gui.moveTo, x, y)
            input_call(gui.mouseDown, button="left", _pause=False)
            try:
                input_call(gui.dragTo, end_x, end_y, duration=0.25, button="left",
                           mouseDownUp=False, _pause=False)
            finally:
                release(gui.mouseUp, button="left")
        elif action == "scroll":
            steps = args["steps"]
            if type(steps) is not int or not 1 <= abs(steps) <= 20:
                raise ValueError("scroll requires 1 to 20 signed steps")
            input_call(gui.moveTo, x, y)
            input_call(gui.scroll, steps)
        elif action == "double_click":
            input_call(gui.doubleClick, x, y, interval=0.08)
        else:
            input_call(gui.click, x, y, button="right" if action == "right_click" else "left")
    elif action == "key":
        keys = args["key"].lower().split("+")
        if not 1 <= len(keys) <= 4 or len(args["key"]) > 50 or any(
            not k or k not in gui.KEYBOARD_KEYS for k in keys
        ):
            raise ValueError("expected a key or chord such as ctrl+a")
        with ExitStack() as held:
            for key in keys:
                input_call(gui.keyDown, key, _pause=False)
                held.callback(release, gui.keyUp, key)
    elif action == "type":
        text = args["text"]
        if not isinstance(text, str) or not 1 <= len(text) <= 256 or not (
            text.isascii() and text.isprintable()
        ):
            raise ValueError("type requires 1 to 256 printable ASCII characters")
        for char in text:
            input_call(gui.write, char, _pause=False)
            time.sleep(0.01)

    check_cancelled()
    changed = False
    screen = previous
    if action != "screenshot":
        deadline = time.monotonic() + timeout / 1000
        while True:
            time.sleep(min(0.08, max(0, deadline - time.monotonic())))
            check_cancelled()
            screen = capture()
            check_cancelled()
            same = same_frame(screen, previous)
            changed = changed or not same
            if (changed and same) or time.monotonic() >= deadline:
                break
            previous = screen
    cx, cy = gui.position()
    return dict(action=action, width=w, height=h, x=frame_coordinate(cx-left, w, width),
                y=frame_coordinate(cy-top, h, height), changed=changed), screen


def read_request(stdin):
    args = json.loads(stdin.readline())
    cancelled = Event()

    def watch():
        try:
            stdin.read(1)
        finally:
            cancelled.set()

    Thread(target=watch, daemon=True).start()
    return args, cancelled.is_set


if __name__ == "__main__":
    try:
        # Use the raw stream: the daemon must not hold a buffered-reader lock
        # when Python exits successfully while its stdin is still open.
        args, cancelled = read_request(sys.stdin.buffer.raw)
        if os.environ.get("XDG_SESSION_TYPE") == "wayland":
            sys.exit("computer_use needs an X11 session on Linux")
        import pyautogui
        from PIL import ImageChops, ImageGrab

        def same_frame(a, b):
            return ImageChops.difference(a, b).getbbox() is None

        metadata, image = perform(pyautogui, ImageGrab.grab, args, cancelled, same_frame)
        sys.stdout.buffer.write(json.dumps(metadata).encode() + b"\n")
        image.save(sys.stdout.buffer, "JPEG", quality=88)
    except ImportError:
        sys.exit("install PyAutoGUI and Pillow in CODDY_COMPUTER_USE_PYTHON")
    except Exception as error:
        sys.exit(f"{type(error).__name__}: {error}")
