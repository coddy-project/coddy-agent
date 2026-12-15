"""One JSON action on stdin. Write a metadata line followed by the JPEG."""
import json
import os
import sys
import time


def perform(gui, grab, args):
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
        return int((value + 0.5) * actual / limit)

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
    timeout = 450
    if action == "wait":
        timeout = args["timeout_ms"]
        if type(timeout) is not int or not 1 <= timeout <= 5000:
            raise ValueError("timeout_ms must be 1..5000")
    elif "x" in args:
        x, y = left + point("x", w, width), top + point("y", h, height)
        if action == "move":
            gui.moveTo(x, y)
        elif action == "drag":
            end_x = left + point("to_x", w, width)
            end_y = top + point("to_y", h, height)
            gui.moveTo(x, y)
            try:
                gui.dragTo(end_x, end_y, duration=0.25, button="left")
            except Exception:
                gui.mouseUp(button="left")
                raise
        elif action == "scroll":
            steps = args["steps"]
            if type(steps) is not int or not 1 <= abs(steps) <= 20:
                raise ValueError("scroll requires 1 to 20 signed steps")
            gui.moveTo(x, y)
            gui.scroll(steps)
        elif action == "double_click":
            gui.doubleClick(x, y, interval=0.08)
        else:
            gui.click(x, y, button="right" if action == "right_click" else "left")
    elif action == "key":
        keys = args["key"].lower().split("+")
        if not 1 <= len(keys) <= 4 or len(args["key"]) > 50 or any(
            not k or k not in gui.KEYBOARD_KEYS for k in keys
        ):
            raise ValueError("expected a key or chord such as ctrl+a")
        gui.hotkey(*keys)
    elif action == "type":
        text = args["text"]
        if not isinstance(text, str) or not 1 <= len(text) <= 256 or not (
            text.isascii() and text.isprintable()
        ):
            raise ValueError("type requires 1 to 256 printable ASCII characters")
        gui.write(text, interval=0.01)

    changed = False
    screen = previous
    if action != "screenshot":
        deadline = time.monotonic() + timeout / 1000
        while True:
            time.sleep(min(0.08, max(0, deadline - time.monotonic())))
            screen = capture()
            same = screen.tobytes() == previous.tobytes()
            changed = changed or not same
            if (changed and same) or time.monotonic() >= deadline:
                break
            previous = screen
    cx, cy = gui.position()
    return dict(action=action, width=w, height=h, x=(cx-left)*w//width,
                y=(cy-top)*h//height, changed=changed), screen


if __name__ == "__main__":
    try:
        if os.environ.get("XDG_SESSION_TYPE") == "wayland":
            sys.exit("computer_use needs an X11 session on Linux")
        import pyautogui
        from PIL import ImageGrab

        metadata, image = perform(pyautogui, ImageGrab.grab, json.load(sys.stdin.buffer))
        sys.stdout.buffer.write(json.dumps(metadata).encode() + b"\n")
        image.save(sys.stdout.buffer, "JPEG", quality=88)
    except ImportError:
        sys.exit("install PyAutoGUI and Pillow in CODDY_COMPUTER_USE_PYTHON")
    except Exception as error:
        sys.exit(f"{type(error).__name__}: {error}")
