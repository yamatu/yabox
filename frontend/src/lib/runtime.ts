// Runtime prefix tokens are replaced in memory by the Go server on startup
// when serving compiled static bundles, avoiding inline HTML config scripts.
const RAW_API_PREFIX = '__APP_API_PREFIX__';
const RAW_CONSOLE_PREFIX = '__APP_CONSOLE_PREFIX__';
const RAW_AUTH_HEADER = '__APP_AUTH_HEADER__';

const UNREPLACED_TOKEN_RE = /^__APP_[A-Z_]+__$/;

function resolveToken(raw: string, fallback: string): string {
  if (!raw || UNREPLACED_TOKEN_RE.test(raw)) {
    return fallback;
  }
  return raw;
}

export const runtime = {
  apiPrefix: resolveToken(
    RAW_API_PREFIX,
    import.meta.env.VITE_API_PREFIX || '/gw',
  ).replace(/\/+$/, ''),
  consolePrefix: resolveToken(
    RAW_CONSOLE_PREFIX,
    import.meta.env.VITE_CONSOLE_PREFIX || '/ops',
  ).replace(/\/+$/, ''),
  authHeader: resolveToken(
    RAW_AUTH_HEADER,
    import.meta.env.VITE_AUTH_HEADER || 'X-Session-Token',
  ),
};
