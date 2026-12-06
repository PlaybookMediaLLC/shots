"""Generate the public image manifest; publish or verify immutable images in R2."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import mimetypes
import os
import re
from pathlib import Path
import subprocess
import urllib.request
import urllib.error
from urllib.parse import quote

ROOT = Path(__file__).resolve().parent.parent
MANIFEST = ROOT / "lib/assets/public-images.json"
BUCKET = "screenshot-studio-public-assets"
ORIGIN = (os.environ.get("NEXT_PUBLIC_R2_PUBLIC_URL") or "https://shots-assets.oppulence.io").rstrip("/")
CACHE = "public, max-age=31536000, immutable"
EXTENSIONS = {".png", ".jpg", ".jpeg", ".webp", ".avif", ".gif", ".svg", ".ico"}
REQUEST_HEADERS = {"User-Agent": "Mozilla/5.0 ShotsAssetPublisher", "Origin": "https://shots.oppulence.io"}


def manifest():
    return {
        "/" + path.relative_to(ROOT / "public").as_posix():
        "static/" + hashlib.sha256(path.read_bytes()).hexdigest()[:20] + "/" + re.sub(r"[^A-Za-z0-9_./-]", "-", path.relative_to(ROOT / "public").as_posix())
        for path in sorted((ROOT / "public").rglob("*"))
        if path.is_file() and path.suffix.lower() in EXTENSIONS
    }


def check_cors(response, local):
    # Public catalog images must also work in previews and after cross-origin redirects.
    if response.headers.get("Access-Control-Allow-Origin") != "*":
        raise RuntimeError(f"Missing public read CORS for {local}; apply infra/storage/public-assets-cors.json and purge the CDN cache")


def verify(item):
    local, key = item
    path = ROOT / "public" / local.lstrip("/")
    with urllib.request.urlopen(urllib.request.Request(ORIGIN + "/" + quote(key), headers=REQUEST_HEADERS), timeout=60) as response:
        check_cors(response, local)
        if response.headers.get("Cache-Control") != CACHE:
            raise RuntimeError("Incorrect cache policy: " + local)
        if hashlib.sha256(response.read()).digest() != hashlib.sha256(path.read_bytes()).digest():
            raise RuntimeError("R2 image bytes do not match: " + local)


def upload(item):
    local, key = item
    path = ROOT / "public" / local.lstrip("/")
    url = ORIGIN + "/" + quote(key)
    try:
        with urllib.request.urlopen(urllib.request.Request(url, method="HEAD", headers=REQUEST_HEADERS), timeout=30) as response:
            if response.headers.get("Cache-Control") == CACHE and int(response.headers.get("Content-Length", 0)) == path.stat().st_size:
                check_cors(response, local)
                return
    except urllib.error.HTTPError as error:
        if error.code != 404:
            raise
    env = dict(os.environ, CLOUDFLARE_ACCOUNT_ID="de345701e5dc7e14d3c079da3e637448")
    result = subprocess.run([
        "npx", "--yes", "wrangler@4.171.0", "r2", "object", "put", BUCKET + "/" + key, "--remote",
        "--file", str(path), "--content-type", mimetypes.guess_type(path)[0] or "application/octet-stream",
        "--cache-control", CACHE,
    ], cwd=ROOT, env=env, capture_output=True, text=True)
    if result.returncode:
        raise RuntimeError("R2 upload failed: " + local)
    verify(item)
    print("Verified " + local, flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--upload", action="store_true")
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--verify", action="store_true", help="Read every CDN image and check bytes, cache policy, and public CORS")
    args = parser.parse_args()
    images = manifest()
    assert images and all(key.startswith("static/") and ".." not in key.split("/") for key in images.values())
    content = json.dumps(images, indent=2) + "\n"
    if args.check or args.verify:
        assert MANIFEST.read_text() == content, "Run npm run assets:manifest after changing public images"
    else:
        MANIFEST.parent.mkdir(parents=True, exist_ok=True)
        MANIFEST.write_text(content)
    if args.upload:
        with ThreadPoolExecutor(max_workers=4) as pool:
            list(pool.map(upload, images.items()))
    if args.verify:
        with ThreadPoolExecutor(max_workers=4) as pool:
            list(pool.map(verify, images.items()))
    print(f"{len(images)} public images {'verified' if args.verify else 'published' if args.upload else 'indexed'}")
