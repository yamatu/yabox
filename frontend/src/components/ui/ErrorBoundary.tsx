import { Component, type ErrorInfo, type ReactNode } from 'react';
import { AlertTriangle, Home, RefreshCw } from 'lucide-react';
import { cn } from '@/lib/cn';
import { Button } from './Button';

const CHUNK_ERROR_PATTERNS = [
  'Unable to preload',
  'ChunkLoadError',
  'Failed to fetch dynamically imported module',
  'Importing a module script failed',
  'error loading dynamically imported module',
  'Loading chunk',
  'Loading CSS chunk',
] as const;

export function isChunkLoadError(error: unknown): boolean {
  if (!error) return false;
  const parts: string[] = [];
  if (error instanceof Error) {
    if (error.name) parts.push(error.name);
    if (error.message) parts.push(error.message);
  } else if (typeof error === 'string') {
    parts.push(error);
  } else if (typeof error === 'object') {
    const record = error as Record<string, unknown>;
    if (typeof record.name === 'string') parts.push(record.name);
    if (typeof record.message === 'string') parts.push(record.message);
  }
  const haystack = parts.join(' ').toLowerCase();
  if (!haystack) return false;
  return CHUNK_ERROR_PATTERNS.some((pattern) =>
    haystack.includes(pattern.toLowerCase()),
  );
}

export interface ErrorBoundaryProps {
  children: ReactNode;
  /** Change this value (e.g. current pathname) to auto-reset the boundary on navigation. */
  resetKey?: string | number;
  /** Layout density: fullscreen for root routes, inline for nested sections. */
  variant?: 'fullscreen' | 'inline';
  /** Destination for the secondary "返回首页" action. Defaults to "/". */
  homeHref?: string;
  className?: string;
}

interface ErrorBoundaryState {
  hasError: boolean;
  error: Error | null;
}

export class ErrorBoundary extends Component<
  ErrorBoundaryProps,
  ErrorBoundaryState
> {
  state: ErrorBoundaryState = {
    hasError: false,
    error: null,
  };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return {
      hasError: true,
      error,
    };
  }

  componentDidCatch(error: Error, errorInfo: ErrorInfo): void {
    console.error('[ErrorBoundary]', error, errorInfo);
  }

  componentDidUpdate(prevProps: ErrorBoundaryProps): void {
    if (this.state.hasError && prevProps.resetKey !== this.props.resetKey) {
      this.setState({ hasError: false, error: null });
    }
  }

  private handleReload = (): void => {
    if (typeof window !== 'undefined') {
      window.location.reload();
    }
  };

  private handleGoHome = (): void => {
    if (typeof window !== 'undefined') {
      window.location.assign(this.props.homeHref || '/');
    }
  };

  render(): ReactNode {
    if (!this.state.hasError) {
      return this.props.children;
    }

    const { variant = 'fullscreen', className } = this.props;
    const chunkError = isChunkLoadError(this.state.error);
    const description = chunkError
      ? '检测到新版资源或模块加载失败，请点击重新加载获取最新版本。'
      : '当前页面渲染时出现意外错误，您可以重新加载页面或返回首页继续使用。';

    const Heading = variant === 'fullscreen' ? 'h1' : 'h2';

    return (
      <div
        className={cn(
          'flex w-full items-center justify-center px-4 text-[var(--ink-primary)]',
          variant === 'fullscreen'
            ? 'min-h-screen bg-[var(--surface-canvas)] py-12'
            : 'min-h-[360px] py-10',
          className,
        )}
      >
        <div
          role="alert"
          className="ui-scale-in w-full max-w-md rounded-2xl border border-[var(--border-default)] bg-[var(--surface-card)] px-6 py-8 text-center shadow-[var(--shadow-card)] sm:px-8"
        >
          <div className="mx-auto flex h-12 w-12 items-center justify-center rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)] text-[var(--status-err)] shadow-[var(--shadow-card)]">
            <AlertTriangle className="h-5 w-5" aria-hidden="true" />
          </div>

          <Heading className="mt-5 text-base font-semibold tracking-tight text-[var(--ink-primary)]">
            页面加载遇到异常
          </Heading>

          <p className="mt-2 text-sm leading-relaxed text-[var(--ink-secondary)]">
            {description}
          </p>

          <div className="mt-6 flex flex-wrap items-center justify-center gap-2.5">
            <Button
              variant="primary"
              size="md"
              leftIcon={<RefreshCw className="h-4 w-4" aria-hidden="true" />}
              onClick={this.handleReload}
            >
              重新加载页面
            </Button>
            <Button
              variant="outline"
              size="md"
              leftIcon={<Home className="h-4 w-4" aria-hidden="true" />}
              onClick={this.handleGoHome}
            >
              返回首页
            </Button>
          </div>
        </div>
      </div>
    );
  }
}
