import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import './index.css';

const PRELOAD_RELOAD_GUARD_KEY = 'app:preload-reload-guard';
const PRELOAD_RELOAD_COOLDOWN_MS = 15_000;

function installVitePreloadRecovery(): void {
  if (typeof window === 'undefined') return;

  window.addEventListener('vite:preloadError', (event) => {
    const currentPath = `${window.location.pathname}${window.location.search}`;
    const now = Date.now();
    let recentlyReloaded = false;

    try {
      const raw = window.sessionStorage.getItem(PRELOAD_RELOAD_GUARD_KEY);
      if (raw) {
        const parsed = JSON.parse(raw) as { path?: unknown; ts?: unknown };
        if (
          parsed.path === currentPath &&
          typeof parsed.ts === 'number' &&
          now - parsed.ts < PRELOAD_RELOAD_COOLDOWN_MS
        ) {
          recentlyReloaded = true;
        }
      }
    } catch {
      // Ignore storage read/parse errors and allow fallback to ErrorBoundary.
    }

    if (recentlyReloaded) {
      return;
    }

    try {
      window.sessionStorage.setItem(
        PRELOAD_RELOAD_GUARD_KEY,
        JSON.stringify({ path: currentPath, ts: now }),
      );
    } catch {
      // Without persistent session guard, avoid blind reload loops; let ErrorBoundary handle it.
      return;
    }

    event.preventDefault();
    window.location.reload();
  });
}

installVitePreloadRecovery();

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
