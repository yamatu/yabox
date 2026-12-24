const AUTH_LOOP_PREFIXES = ['/login', '/register', '/recover', '/auth/exchange'];

/**
 * Strictly validates client-side post-auth redirect paths to prevent open redirects.
 * Rejects protocol-relative URLs (`//evil.com`), backslash tricks (`/\evil.com`),
 * external schemes (`https:`, `javascript:`), control characters, and cross-origin URLs.
 */
export function sanitizeRedirectPath(
  raw: string | null | undefined,
  fallback = '/dashboard',
): string {
  if (!raw) return fallback;
  const trimmed = raw.trim();
  if (
    !trimmed.startsWith('/') ||
    trimmed.startsWith('//') ||
    trimmed.startsWith('/\\') ||
    /[\u0000-\u001f\u007f]/.test(trimmed) ||
    trimmed.includes('\\')
  ) {
    return fallback;
  }

  try {
    const origin =
      typeof window !== 'undefined' && window.location?.origin
        ? window.location.origin
        : 'https://localhost';
    const parsed = new URL(trimmed, origin);
    if (parsed.origin !== origin) return fallback;
    if (
      AUTH_LOOP_PREFIXES.some(
        (prefix) => parsed.pathname === prefix || parsed.pathname.startsWith(`${prefix}/`),
      )
    ) {
      return fallback;
    }
    return `${parsed.pathname}${parsed.search}${parsed.hash}`;
  } catch {
    return fallback;
  }
}

/**
 * Validates external http(s) or safe root-relative URLs (for brand links or background images).
 */
export function sanitizeSafeUrl(raw: string | null | undefined): string | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!trimmed || /[\u0000-\u001f\u007f"'()<>]/.test(trimmed)) return null;
  if (trimmed.startsWith('/') && !trimmed.startsWith('//') && !trimmed.startsWith('/\\')) {
    return trimmed;
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'https:' || parsed.protocol === 'http:') {
      return parsed.toString();
    }
    return null;
  } catch {
    return null;
  }
}
