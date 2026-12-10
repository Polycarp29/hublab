# labhub frontend

Vue 3 + Vite + TypeScript web app for labhub. Architecture: [../docs/ARCHITECTURE.md](../docs/ARCHITECTURE.md).

## Develop

```sh
npm install
npm run dev        # http://localhost:5173, proxies /api (REST + WebSocket) to 127.0.0.1:8080
```

Run the backend on `127.0.0.1:8080` first (see the root README).

## Build

```sh
npm run build      # type-checks, then writes ../backend/internal/web/dist (embedded into labhub-api)
npm run typecheck  # type-check only
```

## Layout

| Path | What |
|---|---|
| `src/styles/tokens.css` | Light/dark design tokens (theme = `th-light` / `th-dark` class on `<html>`) |
| `src/styles/base.css` | Base styles and shared classes (`btn`, `card`, `chip`, `field`, `seg`, `t`, `nav`…) |
| `src/components/` | Design-library components: `LhButton`, `LhStatus`, `LhStatTile`, `LhSparkline`, `LhMeter`, `LhChart`, `LhIcon`, `LhTerminal`, `AppSidebar` |
| `src/api/` | Typed `fetch` client for `/api/v1`, types, formatters |
| `src/stores/` | Pinia stores: `auth`, `theme`, `servers` |
| `src/views/` | One view per screen |

Fonts are self-hosted via `@fontsource`: Poppins (headings, big numbers), Inter (body), JetBrains Mono (IPs, paths, terminal).
