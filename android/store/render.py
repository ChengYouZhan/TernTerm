"""Draws the Google Play images from the plain screenshots in screens/.

    python android/store/render.py        (needs Pillow, and Edge or Chrome)

Writes to fastlane/metadata/android/<locale>/images/. To change a caption,
edit SHOTS or FEATURE below and run it again.
"""
import html
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

from PIL import Image

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent.parent
OUT = ROOT / "fastlane" / "metadata" / "android"

# screenshot, headline, line below it
SHOTS = {
    "en-US": ("en", [
        ("keys", "SSH from your phone", "Ctrl+C, Tab and arrows, always at hand"),
        ("list", "Bring your sessions along", "Import them from Ternterm on your computer"),
        ("hist", "Your commands, one tap away", "History and favorites for each machine"),
        ("access", "Works with Cloudflare Access", "No other app needed, log in with your browser"),
        ("hostkey", "Know what you connect to", "A changed host key is never accepted silently"),
    ]),
    "zh-TW": ("zh", [
        ("keys", "用手機連 SSH", "Ctrl+C、Tab、方向鍵，隨時都在手邊"),
        ("list", "連線設定直接帶著走", "從電腦版 Ternterm 匯入"),
        ("hist", "常用指令，點一下就好", "每台機器各自的歷史與收藏"),
        ("access", "支援 Cloudflare Access", "不必另外裝 App，用瀏覽器登入"),
        ("hostkey", "清楚知道連到哪台機器", "主機金鑰變更時，一定會先問你"),
    ]),
}
FEATURE = {
    "en-US": ("SSH terminal for the machines you look after", "en"),
    "zh-TW": ("隨身的 SSH 終端機，照顧你的每台機器", "zh"),
}

CSS = """
* { box-sizing: border-box; margin: 0; }
html, body { width: 100%; height: 100%; overflow: hidden; }
body { background: #1b2a4b; color: #fff; font-family: "Segoe UI", "Microsoft JhengHei", "Noto Sans TC", sans-serif; }
.phone { display: block; border: 12px solid #0e1830; border-radius: 64px; box-shadow: 0 24px 80px #0008; }
"""


def icon(background=True):
    svg = (ROOT / "docs" / "ternterm.svg").read_text(encoding="utf-8")
    if not background:  # drop the rounded tile, Google Play cuts its own shape
        svg = re.sub(r'<path fill="#(2e4677|1b2a4b)".*?/>', "", svg)
    return svg


def shot(name, title, sub):
    src = (HERE / "screens" / f"{name}.png").as_uri()
    return f"""<style>{CSS}
    header {{ height: 350px; padding: 84px 56px 0; text-align: center; }}
    h1 {{ font-size: 66px; line-height: 1.2; font-weight: 700; white-space: nowrap; }}
    p {{ margin-top: 18px; font-size: 38px; color: #b9d7fb; white-space: nowrap; }}
    .phone {{ width: 820px; margin: 0 auto; }}
    </style><header><h1>{html.escape(title)}</h1><p>{html.escape(sub)}</p></header><img class="phone" src="{src}">"""


def feature(text, lang):
    src = (HERE / "screens" / f"{lang}-keys.png").as_uri()
    return f"""<style>{CSS}
    .text {{ position: absolute; left: 64px; top: 0; bottom: 0; width: 520px; display: flex; flex-direction: column; justify-content: center; }}
    .text svg {{ width: 120px; height: 120px; }}
    h1 {{ font-size: 72px; margin-top: 12px; letter-spacing: -.02em; }}
    p {{ margin-top: 8px; font-size: 30px; line-height: 1.35; color: #b9d7fb; }}
    .phone {{ position: absolute; right: 64px; top: 56px; width: 340px; border-width: 7px; border-radius: 32px; }}
    </style><div class="text">{icon()}<h1>Ternterm</h1><p>{html.escape(text)}</p></div><img class="phone" src="{src}">"""


def browser():
    for c in ("msedge", "google-chrome", "chromium", "chrome",
              r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
              r"C:\Program Files\Google\Chrome\Application\chrome.exe"):
        if found := shutil.which(c):
            return found
    sys.exit("Edge or Chrome is needed to draw the images")


def render(page, size, out, keep_alpha=False):
    out.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as tmp:
        src, png = Path(tmp, "page.html"), Path(tmp, "out.png")
        src.write_text("<!doctype html><meta charset=utf-8>" + page, encoding="utf-8")
        subprocess.run([browser(), "--headless=new", "--hide-scrollbars", "--force-device-scale-factor=1",
                        "--disable-extensions", f"--user-data-dir={tmp}/profile", f"--window-size={size[0]},{size[1]}",
                        f"--screenshot={png}", src.as_uri()], check=True, capture_output=True, timeout=60)
        img = Image.open(png)
        assert img.size == size, (img.size, size)
        img.convert("RGBA" if keep_alpha else "RGB").save(out, optimize=True)
    print("wrote", out.relative_to(ROOT))


def main():
    tile = f"<style>{CSS} svg {{ width: 512px; height: 512px; display: block; transform: scale(.86); }}</style>{icon(False)}"
    for locale, (lang, shots) in SHOTS.items():
        images = OUT / locale / "images"
        for i, (name, title, sub) in enumerate(shots, 1):
            render(shot(f"{lang}-{name}", title, sub), (1080, 1920), images / "phoneScreenshots" / f"{i}_{name}.png")
        render(feature(*FEATURE[locale]), (1024, 500), images / "featureGraphic.png")
        render(tile, (512, 512), images / "icon.png", keep_alpha=True)


if __name__ == "__main__":
    main()
