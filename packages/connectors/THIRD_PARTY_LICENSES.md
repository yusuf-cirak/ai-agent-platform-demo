# Third-party attributions — connector manifests

Some connector manifests in `connectors/manifests/` are **derived** (HTTP request recipes:
endpoint, method, headers, body shape) from the open-source **Activepieces** community pieces.

- **Activepieces** — https://github.com/activepieces/activepieces
- The community pieces (`packages/pieces/community/*`) are licensed **MIT** (root `LICENSE`,
  "MIT Expat", © 2020–2024 Activepieces, Inc.).
- We ship **derived declarative manifests**, not Activepieces source code, and do **not** use any
  code under `packages/ee/**` (commercial license).

MIT License (Activepieces community pieces):

> Permission is hereby granted, free of charge, to any person obtaining a copy of this software
> and associated documentation files, to deal in the Software without restriction, including
> without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
> and/or sell copies of the Software, subject to the copyright notice and this permission notice
> being included. THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND.
