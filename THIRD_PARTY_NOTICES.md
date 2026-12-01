# Third-party notices

## ray.so

The code themes in `clients/apps/web/components/code-image/code-themes-data.ts`
(their names, gradients and syntax palettes) and the code image editor's
controls in `clients/apps/web/components/code-image/` are derived from
[ray.so](https://github.com/raycast/ray-so), which Code Studio
(`clients/apps/web/components/code-studio/`) reuses.

```
MIT License

Copyright (c) 2024 Raycast Technologies Ltd

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

## Shiki and Shiki Magic Move

Code Studio highlights code with [Shiki](https://github.com/shikijs/shiki) and
animates it with [Shiki Magic Move](https://github.com/shikijs/shiki-magic-move),
both MIT licensed (Copyright (c) Pine Wu and Anthony Fu). Their licenses ship in
their npm packages.

## Shots Founder Hub

`founder-hub/` keeps its own path-based licensing, not this repository's
Apache-2.0 license: the community application is MIT
(`founder-hub/LICENSE`) and `founder-hub/enterprise/` is commercially licensed
(`founder-hub/LICENSE.enterprise`). `founder-hub/LICENSING.md` defines the
boundary, and `founder-hub/.github/scripts/check_license_boundary.py` enforces it.
