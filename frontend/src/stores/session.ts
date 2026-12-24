import { create } from 'zustand';
import { persist } from 'zustand/middleware';
import type {
  AuthSessionResponse,
  BootstrapConfig,
  LocaleCode,
  SignInPayload,
  ThemeMode,
  UserRole,
} from '@/types/common';
import type { UserProfileDTO, UserStatusDTO } from '@/types/portal';

export type { ThemeMode };

function detectDefaultLocale(): LocaleCode {
  if (typeof navigator === 'undefined') return 'zh-CN';
  const lang = (navigator.language || navigator.languages?.[0] || '').toLowerCase();
  if (!lang) return 'zh-CN';
  if (
    lang.startsWith('zh-tw') ||
    lang.startsWith('zh-hk') ||
    lang.startsWith('zh-mo') ||
    lang.startsWith('zh-hant')
  ) {
    return 'zh-TW';
  }
  if (lang.startsWith('zh')) return 'zh-CN';
  if (lang.startsWith('ja')) return 'ja-JP';
  if (lang.startsWith('ko')) return 'ko-KR';
  if (lang.startsWith('ru')) return 'ru-RU';
  if (lang.startsWith('vi')) return 'vi-VN';
  if (lang.startsWith('fa')) return 'fa-IR';
  if (lang.startsWith('en')) return 'en-US';
  return 'zh-CN';
}

export function applyThemeToDom(theme: ThemeMode): void {
  if (typeof document === 'undefined') return;
  const prefersDark =
    typeof window !== 'undefined' &&
    window.matchMedia &&
    window.matchMedia('(prefers-color-scheme: dark)').matches;
  const isDark = theme === 'dark' || (theme === 'system' && prefersDark);
  document.documentElement.classList.toggle('dark', isDark);
}

export function applyLocaleToDom(locale: LocaleCode): void {
  if (typeof document === 'undefined') return;
  document.documentElement.lang = locale;
  document.documentElement.dir = locale === 'fa-IR' ? 'rtl' : 'ltr';
}

interface SessionState {
  token: string | null;
  role: UserRole | null;
  profile: UserProfileDTO | null;
  bootstrap: BootstrapConfig | null;
  theme: ThemeMode;
  locale: LocaleCode;
  isLoadingProfile: boolean;
  cookieAuthenticated: boolean;
  hasCheckedSession: boolean;
  setToken: (token: string | null) => void;
  setRole: (role: UserRole | null) => void;
  setProfile: (profile: UserProfileDTO | null) => void;
  setBootstrap: (bootstrap: BootstrapConfig | null) => void;
  setTheme: (theme: ThemeMode) => void;
  setLocale: (locale: LocaleCode) => void;
  applyAuthSession: (session: AuthSessionResponse) => void;
  clearSession: () => void;
  signin: (payload: SignInPayload) => Promise<AuthSessionResponse>;
  signout: () => Promise<void>;
  refreshProfile: () => Promise<UserProfileDTO | null>;
  checkCookieSession: () => Promise<UserStatusDTO | null>;
  loadBootstrap: () => Promise<BootstrapConfig | null>;
}

export const useSessionStore = create<SessionState>()(
  persist(
    (set, get) => ({
      token: null,
      role: null,
      profile: null,
      bootstrap: null,
      theme: 'system',
      locale: detectDefaultLocale(),
      isLoadingProfile: false,
      cookieAuthenticated: false,
      hasCheckedSession: false,

      setToken: (token) => set({ token }),
      setRole: (role) => set({ role }),
      setProfile: (profile) => {
        const derivedRole: UserRole | null = profile
          ? profile.role ?? (profile.is_admin ? 'admin' : profile.is_staff ? 'staff' : 'user')
          : get().role;
        set({ profile, role: derivedRole });
      },
      setBootstrap: (bootstrap) => {
        set({ bootstrap });
        if (bootstrap?.brand?.name && typeof document !== 'undefined') {
          document.title = bootstrap.brand.name;
        }
        const customColor = bootstrap?.theme?.primary_color?.trim();
        if (customColor && typeof document !== 'undefined') {
          document.documentElement.style.setProperty('--accent-primary', customColor);
        }
      },
      setTheme: (theme) => {
        applyThemeToDom(theme);
        set({ theme });
      },
      setLocale: (locale) => {
        applyLocaleToDom(locale);
        set({ locale });
      },
      applyAuthSession: (session) => {
        set({
          token: session.access_token,
          role: session.role,
          cookieAuthenticated: false,
          hasCheckedSession: true,
        });
      },
      clearSession: () =>
        set({
          token: null,
          role: null,
          profile: null,
          cookieAuthenticated: false,
          hasCheckedSession: true,
        }),

      signin: async (payload) => {
        const { signIn } = await import('@/api/auth');
        const session = await signIn(payload);
        get().applyAuthSession(session);
        await get().refreshProfile().catch(() => null);
        return session;
      },

      signout: async () => {
        try {
          if (get().token || get().cookieAuthenticated) {
            const { signOut } = await import('@/api/auth');
            await signOut();
          }
        } catch {
          // Always clear local session even if server token already expired
        } finally {
          get().clearSession();
        }
      },

      refreshProfile: async () => {
        if (!get().token && !get().cookieAuthenticated) {
          set({ profile: null, role: null });
          return null;
        }
        set({ isLoadingProfile: true });
        try {
          const { getProfile, getAuthStatus } = await import('@/api/portal');
          const [profile, status] = await Promise.all([
            getProfile(),
            getAuthStatus().catch(() => null),
          ]);
          const role: UserRole =
            status?.role ??
            profile.role ??
            (profile.is_admin ? 'admin' : profile.is_staff ? 'staff' : 'user');
          set({ profile, role, isLoadingProfile: false });
          return profile;
        } catch {
          set({ isLoadingProfile: false });
          return null;
        }
      },

      checkCookieSession: async () => {
        try {
          const { apiFetch } = await import('@/api/client');
          const res = await apiFetch<UserStatusDTO>('/me/status', {
            method: 'GET',
            skipAuthCleanup: true,
          });
          const status = res.data ?? null;
          if (status?.authenticated) {
            set({
              cookieAuthenticated: true,
              hasCheckedSession: true,
              role: status.role,
            });
            if (!get().profile) {
              void get().refreshProfile().catch(() => null);
            }
            return status;
          }
          set({
            cookieAuthenticated: false,
            hasCheckedSession: true,
          });
          return status;
        } catch {
          set({
            cookieAuthenticated: false,
            hasCheckedSession: true,
          });
          return null;
        }
      },

      loadBootstrap: async () => {
        try {
          const { fetchBootstrap } = await import('@/api/auth');
          const data = await fetchBootstrap();
          get().setBootstrap(data);
          return data;
        } catch {
          return null;
        }
      },
    }),
    {
      name: 'app-session',
      partialize: (state) => ({
        token: state.token,
        role: state.role,
        theme: state.theme,
        locale: state.locale,
      }),
      onRehydrateStorage: () => (state) => {
        if (state) {
          applyThemeToDom(state.theme);
          applyLocaleToDom(state.locale);
        }
      },
    },
  ),
);
