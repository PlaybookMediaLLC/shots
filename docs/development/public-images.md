# Public image delivery

Bundled product images live in the public R2 bucket `screenshot-studio-public-assets`. Workspace uploads continue to use private tenant storage.

The public catalog needs anonymous cross-origin **GET/HEAD** access so the editor can load images and export canvases. Apply the checked-in public policy (never the tenant upload policy):

```sh
npx --yes wrangler@4.171.0 r2 bucket cors set screenshot-studio-public-assets --file infra/storage/public-assets-cors.json
```

Run this command from the repository root with Wrangler authenticated to the Playbook account. After changing CORS, purge cached responses for `shots-assets.oppulence.io` in Cloudflare if they still omit `Access-Control-Allow-Origin: *`. [Cloudflare's CORS guide](https://developers.cloudflare.com/r2/buckets/cors/) explains the custom-domain cache behavior. The policy grants no upload access; private workspace storage keeps its separate policy.

After adding or changing an image under `clients/apps/web/public/`, run these commands from `clients/`:

1. Run `npm run assets:manifest -w screenshot-studio` to regenerate `lib/assets/public-images.json`.
2. Run `npm run upload-all-to-r2 -w screenshot-studio`. It uses pinned Wrangler with explicit remote uploads and verifies uploaded bytes, cache headers, and public CORS. Unchanged objects are reused only when CORS works too.
3. Run `npm run assets:verify -w screenshot-studio`. This reads every catalog image from the CDN and checks its bytes, immutable cache policy, and CORS response. It fails on missing images or broken browser delivery, without changing local files or R2. Set `NEXT_PUBLIC_R2_PUBLIC_URL` to verify a different delivery origin.
4. Commit the image and manifest together before deploying. The unit suite rejects a stale manifest; the web image workflow verifies live R2 delivery before building an image that omits the files.

`NEXT_PUBLIC_R2_PUBLIC_URL` enables production delivery and must be set at build time. `publicImageUrl()` returns a direct, content-versioned R2 URL with a one-year immutable browser cache. CORS allows canvas and video exports to read these images. Existing saved local image paths (including encoded filenames) and `/r2-assets/…` links redirect to the CDN. Changing an image changes its URL, so cached old versions cannot hide an update.

Production Docker builds omit the manifest-listed public images when R2 is configured. Local builds without R2 keep serving bundled files. Fonts and other runtime assets remain bundled. Publish images before deploying; keep old immutable objects so existing saved projects remain usable.

Server-generated product shots use the same mockup catalog as the editor. The compositor fetches CDN frames and screen masks as bytes before passing them to Sharp; local development paths still work without R2. Failed downloads surface as tool errors instead of producing a missing or blank device frame.
