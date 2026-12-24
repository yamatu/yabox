import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  Archive,
  ArrowRight,
  ArrowRightLeft,
  Check,
  CheckCircle2,
  Code2,
  Copy,
  Database,
  Download,
  Play,
  Radio,
  Save,
  ShieldAlert,
  ShieldCheck,
  Upload,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  exportMigrationSnapshot,
  getMigrationBridgeStatus,
  getMigrationFleetConfigs,
  inspectMigrationSource,
  runMigrationImport,
  updateMigrationBridgeConfig,
} from '@/api/console';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  Input,
  Select,
  Spinner,
  StatCard,
  Switch,
  Tabs,
  Textarea,
  copyToClipboard,
  formatRelativeTime,
  getProtocolColor,
} from '@/components/ui';
import type { MigrationImportResultDTO, MigrationInspectReportDTO } from '@/types/console';
import { ConsolePageHeader, downloadTextFile, showErrorToast } from './shared';
import { getBridgeChannelLabel, useInfraT } from './consoleI18nInfra';

export function MigrationPage() {
  const { t, locale } = useInfraT();
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<'inspect' | 'import' | 'bridge' | 'fleet'>('inspect');

  // Shared source DB inputs
  const [driver, setDriver] = useState<'mysql' | 'postgres' | 'sqlite'>('mysql');
  const [dsn, setDsn] = useState('');
  const [tablePrefix, setTablePrefix] = useState('v2_');
  const [dryRun, setDryRun] = useState(true);

  const [inspectReport, setInspectReport] = useState<MigrationInspectReportDTO | null>(null);
  const [importResult, setImportResult] = useState<MigrationImportResultDTO | null>(null);
  const [snapshotFile, setSnapshotFile] = useState<File | null>(null);

  // Transition Bridge state
  const [nodeBridgeEnabled, setNodeBridgeEnabled] = useState(false);
  const [subBridgeEnabled, setSubBridgeEnabled] = useState(false);
  const [allowedHostsText, setAllowedHostsText] = useState('');
  const [allowedCidrsText, setAllowedCidrsText] = useState('');
  const [sunsetAt, setSunsetAt] = useState('');

  // Fleet Node Config Generator state
  const [fleetFormat, setFleetFormat] = useState<'v2bx' | 'xrayr' | 'edge-agent'>('v2bx');
  const [fleetMode, setFleetMode] = useState<'native' | 'bridge'>('native');
  const [importFocus, setImportFocus] = useState<'live' | 'snapshot' | null>(null);
  const [copiedFleetNodeId, setCopiedFleetNodeId] = useState<number | null>(null);

  const bridgeStatusQuery = useQuery({
    queryKey: ['console', 'migration-bridge'],
    queryFn: getMigrationBridgeStatus,
    enabled: tab === 'bridge',
    refetchInterval: 15_000,
  });

  useEffect(() => {
    if (bridgeStatusQuery.data) {
      setNodeBridgeEnabled(bridgeStatusQuery.data.node_bridge_enabled);
      setSubBridgeEnabled(bridgeStatusQuery.data.sub_bridge_enabled);
    }
  }, [bridgeStatusQuery.data]);

  const fleetConfigsQuery = useQuery({
    queryKey: ['console', 'migration-fleet', fleetFormat, fleetMode],
    queryFn: () => getMigrationFleetConfigs({ format: fleetFormat, mode: fleetMode }),
    enabled: tab === 'fleet',
  });

  const inspectMut = useMutation({
    mutationFn: () =>
      inspectMigrationSource({
        driver,
        dsn: dsn.trim(),
        table_prefix: tablePrefix.trim() || 'v2_',
      }),
    onSuccess: (report) => {
      setInspectReport(report);
      toast.success(t('mig.toast.inspectOk'));
    },
    onError: (e) => showErrorToast(e, t('mig.toast.inspectFail')),
  });

  const importDbMut = useMutation({
    mutationFn: () =>
      runMigrationImport({
        driver,
        dsn: dsn.trim(),
        table_prefix: tablePrefix.trim() || 'v2_',
        dry_run: dryRun,
      }),
    onSuccess: (res) => {
      setImportResult(res);
      toast.success(res.dry_run ? t('mig.toast.dryOk') : t('mig.toast.importOk'));
    },
    onError: (e) => showErrorToast(e, t('mig.toast.importFail')),
  });

  const importSnapshotMut = useMutation({
    mutationFn: (file: File) => {
      const fd = new FormData();
      fd.append('archive', file);
      fd.append('dry_run', dryRun ? 'true' : 'false');
      return runMigrationImport(fd);
    },
    onSuccess: (res) => {
      setImportResult(res);
      toast.success(res.dry_run ? t('mig.toast.snapDryOk') : t('mig.toast.snapImportOk'));
    },
    onError: (e) => showErrorToast(e, t('mig.toast.snapImportFail')),
  });

  const saveBridgeMut = useMutation({
    mutationFn: () =>
      updateMigrationBridgeConfig({
        node_bridge_enabled: nodeBridgeEnabled,
        sub_bridge_enabled: subBridgeEnabled,
        allowed_hosts: allowedHostsText
          .split('\n')
          .map((s) => s.trim())
          .filter(Boolean),
        allowed_cidrs: allowedCidrsText
          .split('\n')
          .map((s) => s.trim())
          .filter(Boolean),
        sunset_at: sunsetAt.trim() || null,
      }),
    onSuccess: () => {
      toast.success(t('mig.toast.bridgeSaved'));
      void queryClient.invalidateQueries({ queryKey: ['console', 'migration-bridge'] });
    },
    onError: (e) => showErrorToast(e, t('mig.toast.bridgeFail')),
  });

  const bridge = bridgeStatusQuery.data;
  const totalBridgeNodes = (bridge?.native_nodes_count ?? 0) + (bridge?.legacy_nodes_count ?? 0);
  const nativePct =
    totalBridgeNodes > 0
      ? Math.round(((bridge?.native_nodes_count ?? 0) / totalBridgeNodes) * 100)
      : 100;

  const modeCards: Array<{
    key: 'modeA' | 'modeB' | 'modeC';
    tag: string;
    title: string;
    desc: string;
    icon: typeof Database;
    active: boolean;
    onSelect: () => void;
  }> = [
    {
      key: 'modeA',
      tag: t('mig.modeA.tag'),
      title: t('mig.modeA.title'),
      desc: t('mig.modeA.desc'),
      icon: Database,
      active: tab === 'inspect',
      onSelect: () => {
        setImportFocus(null);
        setTab('inspect');
      },
    },
    {
      key: 'modeB',
      tag: t('mig.modeB.tag'),
      title: t('mig.modeB.title'),
      desc: t('mig.modeB.desc'),
      icon: ArrowRightLeft,
      active: tab === 'import' && importFocus !== 'snapshot',
      onSelect: () => {
        setImportFocus('live');
        setTab('import');
      },
    },
    {
      key: 'modeC',
      tag: t('mig.modeC.tag'),
      title: t('mig.modeC.title'),
      desc: t('mig.modeC.desc'),
      icon: Archive,
      active: tab === 'import' && importFocus === 'snapshot',
      onSelect: () => {
        setImportFocus('snapshot');
        setTab('import');
      },
    },
  ];

  const workflowSteps: Array<{
    key: 'inspect' | 'import' | 'bridge' | 'fleet';
    label: string;
    done: boolean;
  }> = [
    { key: 'inspect', label: t('mig.step1'), done: Boolean(inspectReport?.ready) },
    { key: 'import', label: t('mig.step2'), done: Boolean(importResult) },
    { key: 'bridge', label: t('mig.step3'), done: Boolean(bridge && bridge.legacy_nodes_count === 0) },
    { key: 'fleet', label: t('mig.step4'), done: Boolean((fleetConfigsQuery.data ?? []).length > 0 && tab === 'fleet') },
  ];

  return (
    <div className="space-y-6">
      <ConsolePageHeader title={t('mig.title')} description={t('mig.description')} />

      {/* Guided Mode A (原库直连) / Mode B (跨库导入) / Mode C (快照归档) Selector Cards */}
      <div className="grid grid-cols-1 gap-3.5 md:grid-cols-3">
        {modeCards.map((card) => {
          const Icon = card.icon;
          return (
            <button
              key={card.key}
              type="button"
              onClick={card.onSelect}
              className={`group rounded-xl border p-4 text-left transition-all cursor-pointer ${
                card.active
                  ? 'border-[var(--accent-primary)]/50 bg-[var(--accent-soft)]/55 shadow-[var(--shadow-card)]'
                  : 'border-[var(--border-default)] bg-[var(--surface-card)] hover:border-[var(--accent-primary)]/35'
              }`}
            >
              <div className="flex items-center justify-between gap-2">
                <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--accent-primary)]">
                  <Icon className="h-3.5 w-3.5" />
                  {card.tag}
                </span>
                <ArrowRight className="h-3.5 w-3.5 text-[var(--ink-muted)] transition-transform group-hover:translate-x-0.5" />
              </div>
              <div className="mt-2 text-sm font-semibold text-[var(--ink-primary)]">
                {card.title}
              </div>
              <p className="mt-1 text-xs leading-relaxed text-[var(--ink-muted)]">{card.desc}</p>
            </button>
          );
        })}
      </div>

      {/* Visual 4-Step Cutover Progress Indicator */}
      <div className="grid grid-cols-2 gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-2.5 shadow-[var(--shadow-card)] lg:grid-cols-4">
        {workflowSteps.map((step) => {
          const isCurrent = tab === step.key;
          return (
            <button
              key={step.key}
              type="button"
              onClick={() => setTab(step.key)}
              className={`flex items-center gap-2 rounded-lg px-3 py-2 text-left text-xs font-medium transition-colors cursor-pointer ${
                isCurrent
                  ? 'bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                  : 'text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)]'
              }`}
            >
              {step.done ? (
                <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-500" />
              ) : (
                <span
                  className={`h-2 w-2 shrink-0 rounded-full ${
                    isCurrent ? 'bg-[var(--accent-primary)]' : 'bg-[var(--border-strong)]'
                  }`}
                />
              )}
              <span className="truncate">{step.label}</span>
            </button>
          );
        })}
      </div>

      <Tabs
        value={tab}
        onChange={setTab}
        variant="underline"
        items={[
          { key: 'inspect', label: t('mig.tab.inspect'), icon: <Database className="h-4 w-4" /> },
          { key: 'import', label: t('mig.tab.import'), icon: <Archive className="h-4 w-4" /> },
          { key: 'bridge', label: t('mig.tab.bridge'), icon: <Radio className="h-4 w-4" /> },
          { key: 'fleet', label: t('mig.tab.fleet'), icon: <Code2 className="h-4 w-4" /> },
        ]}
      />

      {/* TAB 1: Database Connection Inspector */}
      {tab === 'inspect' ? (
        <div className="space-y-6">
          <Card>
            <CardHeader>
              <div>
                <CardTitle>{t('mig.inspect.title')}</CardTitle>
                <CardDescription>{t('mig.inspect.desc')}</CardDescription>
              </div>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="grid grid-cols-1 gap-4 md:grid-cols-12">
                <Select
                  label={t('mig.inspect.engine')}
                  value={driver}
                  onChange={(e) => setDriver(e.target.value as 'mysql' | 'postgres' | 'sqlite')}
                  options={[
                    { value: 'mysql', label: 'MySQL / MariaDB' },
                    { value: 'postgres', label: 'PostgreSQL' },
                    { value: 'sqlite', label: 'SQLite' },
                  ]}
                  containerClassName="md:col-span-3"
                />
                <Input
                  label={t('mig.inspect.dsn')}
                  value={dsn}
                  onChange={(e) => setDsn(e.target.value)}
                  placeholder={
                    driver === 'sqlite'
                      ? '/data/legacy-panel.sqlite'
                      : driver === 'postgres'
                        ? 'postgres://user:pass@127.0.0.1:5432/panel?sslmode=disable'
                        : 'user:pass@tcp(127.0.0.1:3306)/panel?parseTime=true'
                  }
                  containerClassName="md:col-span-7"
                />
                <Input
                  label={t('mig.inspect.prefix')}
                  value={tablePrefix}
                  onChange={(e) => setTablePrefix(e.target.value)}
                  containerClassName="md:col-span-2"
                />
              </div>
              <div className="flex justify-end">
                <Button
                  loading={inspectMut.isPending}
                  disabled={!dsn.trim()}
                  onClick={() => inspectMut.mutate()}
                  leftIcon={<Play className="h-3.5 w-3.5" />}
                >
                  {t('mig.inspect.run')}
                </Button>
              </div>
            </CardContent>
          </Card>

          {inspectReport ? (
            <div className="space-y-4">
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4">
                <div className="flex flex-wrap items-center gap-3">
                  <Badge variant={inspectReport.ready ? 'success' : 'danger'} dot>
                    {inspectReport.ready ? t('mig.inspect.ready') : t('mig.inspect.actionRequired')}
                  </Badge>
                  <Badge variant="info">{inspectReport.driver.toUpperCase()}</Badge>
                  <span className="text-sm font-medium text-[var(--ink-primary)]">
                    {t('mig.inspect.schemaGen')}
                    <strong>{inspectReport.schema_generation}</strong>
                  </span>
                </div>
                <Button
                  size="sm"
                  onClick={() => setTab('import')}
                  rightIcon={<ArrowRight className="h-3.5 w-3.5" />}
                >
                  {t('mig.inspect.proceedImport')}
                </Button>
              </div>

              {inspectReport.warnings.length > 0 ? (
                <Card className="border-amber-500/40 bg-amber-500/5">
                  <CardHeader className="pb-2">
                    <CardTitle className="flex items-center gap-2 text-sm text-amber-700 dark:text-amber-300">
                      <AlertTriangle className="h-4 w-4" /> {t('mig.inspect.warningsTitle')}
                    </CardTitle>
                  </CardHeader>
                  <CardContent>
                    <ul className="list-disc space-y-1 pl-5 text-xs text-amber-800 dark:text-amber-200">
                      {inspectReport.warnings.map((w, i) => (
                        <li key={i}>{w}</li>
                      ))}
                    </ul>
                  </CardContent>
                </Card>
              ) : null}

              {inspectReport.email_collisions.length > 0 ? (
                <Card className="border-rose-500/40 bg-rose-500/5">
                  <CardHeader className="pb-2">
                    <CardTitle className="text-sm text-rose-600 dark:text-rose-400">
                      {t('mig.inspect.collisionsTitle', {
                        count: inspectReport.email_collisions.length,
                      })}
                    </CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-2 text-xs">
                    {inspectReport.email_collisions.map((c) => (
                      <div
                        key={c.normalized}
                        className="rounded-lg border border-rose-500/20 bg-[var(--surface-card)] p-2.5"
                      >
                        <div className="font-mono font-semibold">{c.normalized}</div>
                        <div className="text-[var(--ink-muted)]">
                          {t('mig.inspect.collidingRows')}
                          {c.emails.join(', ')}
                        </div>
                      </div>
                    ))}
                  </CardContent>
                </Card>
              ) : null}

              <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
                <Card>
                  <CardHeader className="pb-2">
                    <CardTitle className="text-sm">{t('mig.inspect.tableCounts')}</CardTitle>
                  </CardHeader>
                  <CardContent>
                    <div className="grid grid-cols-2 gap-2 text-xs">
                      {Object.entries(inspectReport.table_counts).map(([tbl, cnt]) => (
                        <div
                          key={tbl}
                          className="flex items-center justify-between rounded-lg bg-[var(--surface-subtle)] px-2.5 py-1.5"
                        >
                          <span className="truncate font-mono">{tbl}</span>
                          <span className="font-mono font-semibold tabular-nums">{cnt}</span>
                        </div>
                      ))}
                    </div>
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader className="pb-2">
                    <CardTitle className="text-sm">{t('mig.inspect.algoDiff')}</CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-4 text-xs">
                    <div>
                      <div className="mb-1.5 font-semibold text-[var(--ink-secondary)]">
                        {t('mig.inspect.algoTitle')}
                      </div>
                      <div className="flex flex-wrap gap-2">
                        {Object.entries(inspectReport.password_algos).map(([algo, cnt]) => (
                          <Badge key={algo} variant="primary" className="tabular-nums">
                            {algo}: {cnt}
                          </Badge>
                        ))}
                      </div>
                    </div>
                    {inspectReport.missing_tables.length > 0 ? (
                      <div>
                        <div className="mb-1 font-semibold text-amber-600">
                          {t('mig.inspect.missingTables')}
                        </div>
                        <div className="flex flex-wrap gap-1.5">
                          {inspectReport.missing_tables.map((tbl) => (
                            <Badge key={tbl} variant="warning" size="sm">
                              {tbl}
                            </Badge>
                          ))}
                        </div>
                      </div>
                    ) : null}
                    {inspectReport.missing_columns.length > 0 ? (
                      <div>
                        <div className="mb-1 font-semibold text-amber-600">
                          {t('mig.inspect.missingCols')}
                        </div>
                        <div className="flex flex-wrap gap-1.5">
                          {inspectReport.missing_columns.map((c) => (
                            <Badge key={c} variant="warning" size="sm">
                              {c}
                            </Badge>
                          ))}
                        </div>
                      </div>
                    ) : null}
                  </CardContent>
                </Card>
              </div>
            </div>
          ) : null}
        </div>
      ) : null}

      {/* TAB 2: Live Cross-DB Import & Portable Snapshots */}
      {tab === 'import' ? (
        <div className="space-y-6">
          <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
            {/* Cross-DB Live Import */}
            <Card
              className={
                importFocus === 'live'
                  ? 'border-[var(--accent-primary)]/50 ring-1 ring-[var(--accent-primary)]/20'
                  : undefined
              }
            >
              <CardHeader>
                <div>
                  <CardTitle className="text-base">{t('mig.import.liveTitle')}</CardTitle>
                  <CardDescription>{t('mig.import.liveDesc')}</CardDescription>
                </div>
              </CardHeader>
              <CardContent className="space-y-4">
                <Select
                  label={t('mig.import.sourceEngine')}
                  value={driver}
                  onChange={(e) => setDriver(e.target.value as 'mysql' | 'postgres' | 'sqlite')}
                  options={[
                    { value: 'mysql', label: 'MySQL / MariaDB' },
                    { value: 'postgres', label: 'PostgreSQL' },
                    { value: 'sqlite', label: 'SQLite' },
                  ]}
                />
                <Input
                  label={t('mig.import.sourceDsn')}
                  value={dsn}
                  onChange={(e) => setDsn(e.target.value)}
                  placeholder="user:pass@tcp(127.0.0.1:3306)/panel?parseTime=true"
                />
                <Input
                  label={t('mig.inspect.prefix')}
                  value={tablePrefix}
                  onChange={(e) => setTablePrefix(e.target.value)}
                />
                <Switch
                  checked={dryRun}
                  onChange={setDryRun}
                  label={t('mig.import.dryRun')}
                  description={t('mig.import.dryRunDesc')}
                />
                <Button
                  loading={importDbMut.isPending}
                  disabled={!dsn.trim()}
                  onClick={() => importDbMut.mutate()}
                  leftIcon={<Play className="h-3.5 w-3.5" />}
                  className="w-full"
                >
                  {dryRun ? t('mig.import.runDry') : t('mig.import.runLive')}
                </Button>
              </CardContent>
            </Card>

            {/* Portable .jsonl.gz Snapshot Export & Import */}
            <Card
              className={
                importFocus === 'snapshot'
                  ? 'border-[var(--accent-primary)]/50 ring-1 ring-[var(--accent-primary)]/20'
                  : undefined
              }
            >
              <CardHeader>
                <div>
                  <CardTitle className="text-base">{t('mig.import.snapTitle')}</CardTitle>
                  <CardDescription>{t('mig.import.snapDesc')}</CardDescription>
                </div>
              </CardHeader>
              <CardContent className="space-y-5">
                <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
                  <div className="text-xs font-semibold text-[var(--ink-primary)]">
                    {t('mig.import.exportTitle')}
                  </div>
                  <p className="mt-1 text-xs text-[var(--ink-muted)]">
                    {t('mig.import.exportDesc')}
                  </p>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() =>
                      exportMigrationSnapshot().catch((e) =>
                        showErrorToast(e, t('mig.toast.exportFail')),
                      )
                    }
                    leftIcon={<Download className="h-3.5 w-3.5" />}
                    className="mt-3"
                  >
                    {t('mig.import.exportBtn')}
                  </Button>
                </div>

                <div className="space-y-3 rounded-xl border border-[var(--border-default)] p-4">
                  <div className="text-xs font-semibold text-[var(--ink-primary)]">
                    {t('mig.import.uploadTitle')}
                  </div>
                  <label className="flex cursor-pointer flex-col items-center justify-center rounded-xl border-2 border-dashed border-[var(--border-default)] p-5 text-center transition-colors hover:border-[var(--accent-primary)]/50">
                    <Upload className="h-6 w-6 text-[var(--ink-muted)]" />
                    <span className="mt-2 text-xs font-medium text-[var(--ink-primary)]">
                      {snapshotFile ? snapshotFile.name : t('mig.import.chooseFile')}
                    </span>
                    <input
                      type="file"
                      accept=".gz,.jsonl.gz"
                      className="hidden"
                      onChange={(e) => setSnapshotFile(e.target.files?.[0] ?? null)}
                    />
                  </label>
                  <Button
                    size="sm"
                    disabled={!snapshotFile}
                    loading={importSnapshotMut.isPending}
                    onClick={() => snapshotFile && importSnapshotMut.mutate(snapshotFile)}
                    className="w-full"
                  >
                    {dryRun ? t('mig.import.runSnapDry') : t('mig.import.runSnapLive')}
                  </Button>
                </div>
              </CardContent>
            </Card>
          </div>

          {importResult ? (
            <Card className="border-emerald-500/30 bg-emerald-500/5">
              <CardHeader className="pb-2">
                <CardTitle className="flex items-center gap-2 text-sm tabular-nums text-emerald-700 dark:text-emerald-400">
                  <CheckCircle2 className="h-4 w-4" />
                  {importResult.dry_run
                    ? t('mig.import.resultDry')
                    : t('mig.import.resultLive')}{' '}
                  ({t('mig.import.duration', { ms: importResult.duration_ms })})
                </CardTitle>
              </CardHeader>
              <CardContent className="space-y-3">
                <div className="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
                  {Object.entries(importResult.tables_imported).map(([tbl, cnt]) => (
                    <div
                      key={tbl}
                      className="flex items-center justify-between rounded-lg bg-[var(--surface-card)] px-2.5 py-1.5"
                    >
                      <span className="truncate font-mono">{tbl}</span>
                      <span className="font-mono font-semibold tabular-nums">{cnt}</span>
                    </div>
                  ))}
                </div>
                {importResult.warnings.length > 0 ? (
                  <ul className="list-disc space-y-1 pl-5 text-xs text-amber-700 dark:text-amber-300">
                    {importResult.warnings.map((w, i) => (
                      <li key={i}>{w}</li>
                    ))}
                  </ul>
                ) : null}
              </CardContent>
            </Card>
          ) : null}
        </div>
      ) : null}

      {/* TAB 3: Opt-In Transition Bridge */}
      {tab === 'bridge' ? (
        <div className="space-y-6">
          <div className="flex items-start gap-3 rounded-xl border border-amber-500/35 bg-amber-500/10 p-4 text-xs leading-relaxed text-amber-900 dark:text-amber-200">
            <ShieldAlert className="mt-0.5 h-5 w-5 shrink-0 text-amber-600 dark:text-amber-400" />
            <div className="space-y-1">
              <div className="font-semibold">{t('mig.bridge.noticeTitle')}</div>
              <p>{t('mig.bridge.noticeDesc')}</p>
            </div>
          </div>

          <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
            <StatCard
              title={t('mig.bridge.kpiNativeNodes')}
              value={<span className="tabular-nums">{bridge?.native_nodes_count ?? 0}</span>}
              subtitle={t('mig.bridge.kpiNativeSub', { pct: nativePct })}
            />
            <StatCard
              title={t('mig.bridge.kpiLegacyNodes')}
              value={<span className="tabular-nums">{bridge?.legacy_nodes_count ?? 0}</span>}
              highlight={(bridge?.legacy_nodes_count ?? 0) > 0}
              subtitle={t('mig.bridge.kpiLegacySub')}
            />
            <StatCard
              title={t('mig.bridge.kpiNativeHits')}
              value={<span className="tabular-nums">{bridge?.native_sub_hits_24h ?? 0}</span>}
            />
            <StatCard
              title={t('mig.bridge.kpiLegacyHits')}
              value={<span className="tabular-nums">{bridge?.legacy_sub_hits_24h ?? 0}</span>}
            />
          </div>

          <div className="grid grid-cols-1 gap-6 lg:grid-cols-12">
            <Card className="lg:col-span-5">
              <CardHeader>
                <div>
                  <CardTitle className="text-sm">{t('mig.bridge.policyTitle')}</CardTitle>
                  <CardDescription>{t('mig.bridge.policyDesc')}</CardDescription>
                </div>
              </CardHeader>
              <CardContent className="space-y-4">
                <Switch
                  checked={nodeBridgeEnabled}
                  onChange={setNodeBridgeEnabled}
                  label={t('mig.bridge.nodeSwitch')}
                />
                <Switch
                  checked={subBridgeEnabled}
                  onChange={setSubBridgeEnabled}
                  label={t('mig.bridge.subSwitch')}
                />
                <Textarea
                  label={t('mig.bridge.allowedHosts')}
                  rows={3}
                  value={allowedHostsText}
                  onChange={(e) => setAllowedHostsText(e.target.value)}
                  placeholder="sync.internal.example"
                  className="font-mono text-xs"
                />
                <Textarea
                  label={t('mig.bridge.allowedCidrs')}
                  rows={3}
                  value={allowedCidrsText}
                  onChange={(e) => setAllowedCidrsText(e.target.value)}
                  placeholder="203.0.113.10/32"
                  className="font-mono text-xs"
                />
                <Input
                  label={t('mig.bridge.sunset')}
                  value={sunsetAt}
                  onChange={(e) => setSunsetAt(e.target.value)}
                  placeholder="2027-02-01T00:00:00Z"
                />
                <Button
                  loading={saveBridgeMut.isPending}
                  onClick={() => saveBridgeMut.mutate()}
                  leftIcon={<Save className="h-3.5 w-3.5" />}
                  className="w-full"
                >
                  {t('mig.bridge.savePolicy')}
                </Button>
              </CardContent>
            </Card>

            <Card className="lg:col-span-7">
              <CardHeader>
                <div>
                  <CardTitle className="text-sm">{t('mig.bridge.telemetryTitle')}</CardTitle>
                  <CardDescription>{t('mig.bridge.telemetryDesc')}</CardDescription>
                </div>
                <Badge variant={nativePct === 100 ? 'success' : 'warning'} className="tabular-nums">
                  {t('mig.bridge.nativePctBadge', { pct: nativePct })}
                </Badge>
              </CardHeader>
              <CardContent className="space-y-3">
                <div className="h-2 w-full overflow-hidden rounded-full bg-[var(--surface-subtle)]">
                  <div
                    className="h-full rounded-full bg-emerald-500 transition-all"
                    style={{ width: `${nativePct}%` }}
                  />
                </div>
                {bridgeStatusQuery.isLoading ? (
                  <div className="flex justify-center py-6">
                    <Spinner />
                  </div>
                ) : (bridge?.nodes ?? []).length === 0 ? (
                  <div className="py-8 text-center text-xs text-[var(--ink-muted)]">
                    {t('mig.bridge.noTelemetry')}
                  </div>
                ) : (
                  <div className="max-h-80 divide-y divide-[var(--border-default)] overflow-y-auto">
                    {(bridge?.nodes ?? []).map((n) => (
                      <div
                        key={n.node_id}
                        className="flex items-center justify-between py-2.5 text-xs"
                      >
                        <div className="tabular-nums">
                          <span className="font-mono text-[var(--ink-muted)]">#{n.node_id}</span>{' '}
                          <span className="font-medium text-[var(--ink-primary)]">
                            {n.node_name}
                          </span>
                        </div>
                        <div className="flex items-center gap-2">
                          <Badge
                            variant={
                              n.channel.startsWith('native')
                                ? 'success'
                                : n.channel === 'idle'
                                  ? 'neutral'
                                  : 'warning'
                            }
                            size="sm"
                          >
                            {getBridgeChannelLabel(t, n.channel)}
                          </Badge>
                          <span className="text-[11px] tabular-nums text-[var(--ink-muted)]">
                            {formatRelativeTime(n.last_seen_at, locale)}
                          </span>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        </div>
      ) : null}

      {/* TAB 4: Fleet Node Config Generator (V2bX / XrayR / Edge) */}
      {tab === 'fleet' ? (
        <div className="space-y-4">
          <div className="flex items-start gap-3 rounded-xl border border-emerald-500/30 bg-emerald-500/8 p-4 text-xs leading-relaxed text-emerald-900 dark:text-emerald-200">
            <ShieldCheck className="mt-0.5 h-5 w-5 shrink-0 text-emerald-600 dark:text-emerald-400" />
            <div className="space-y-1">
              <div className="font-semibold">{t('mig.fleet.stealthBannerTitle')}</div>
              <p>{t('mig.fleet.stealthBannerDesc')}</p>
            </div>
          </div>

          {/* Zero-FOFA Stealth Prefix vs Opt-In Bridge Compatibility Tips */}
          <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4 shadow-[var(--shadow-card)]">
            <div className="mb-3 text-xs font-semibold text-[var(--ink-primary)]">
              {t('mig.compat.title')}
            </div>
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/5 p-3">
                <div className="flex items-center gap-1.5 text-xs font-semibold text-emerald-700 dark:text-emerald-400">
                  <ShieldCheck className="h-3.5 w-3.5 shrink-0" />
                  <span>{t('mig.compat.nativeTitle')}</span>
                </div>
                <p className="mt-1.5 text-xs leading-relaxed text-[var(--ink-secondary)]">
                  {t('mig.compat.nativeDesc')}
                </p>
              </div>
              <div className="rounded-lg border border-amber-500/30 bg-amber-500/5 p-3">
                <div className="flex items-center gap-1.5 text-xs font-semibold text-amber-700 dark:text-amber-300">
                  <ShieldAlert className="h-3.5 w-3.5 shrink-0" />
                  <span>{t('mig.compat.bridgeTitle')}</span>
                </div>
                <p className="mt-1.5 text-xs leading-relaxed text-[var(--ink-secondary)]">
                  {t('mig.compat.bridgeDesc')}
                </p>
              </div>
            </div>
          </div>

          <Card>
            <CardContent className="flex flex-wrap items-end justify-between gap-4 pt-5">
              <div className="flex flex-wrap items-end gap-3">
                <Select
                  label={t('mig.fleet.formatLabel')}
                  value={fleetFormat}
                  onChange={(e) => setFleetFormat(e.target.value as 'v2bx' | 'xrayr' | 'edge-agent')}
                  options={[
                    { value: 'v2bx', label: 'V2bX (JSON)' },
                    { value: 'xrayr', label: 'XrayR (YAML)' },
                    { value: 'edge-agent', label: 'Edge Agent (YAML)' },
                  ]}
                  containerClassName="min-w-[180px]"
                />
                <Select
                  label={t('mig.fleet.modeLabel')}
                  value={fleetMode}
                  onChange={(e) => setFleetMode(e.target.value as 'native' | 'bridge')}
                  options={[
                    { value: 'native', label: t('mig.fleet.modeNative') },
                    { value: 'bridge', label: t('mig.fleet.modeBridge') },
                  ]}
                  containerClassName="min-w-[200px]"
                />
              </div>
              <Button
                size="sm"
                variant="outline"
                disabled={!fleetConfigsQuery.data?.length}
                onClick={() => {
                  const entries = fleetConfigsQuery.data ?? [];
                  const combined = entries
                    .map(
                      (e) =>
                        `# === Node #${e.node_id}: ${e.node_name} (${e.filename}) ===\n${e.content}`,
                    )
                    .join('\n\n');
                  downloadTextFile(`fleet-${fleetFormat}-${fleetMode}.txt`, combined);
                }}
                leftIcon={<Download className="h-3.5 w-3.5" />}
              >
                {t('mig.fleet.downloadAll', { count: fleetConfigsQuery.data?.length ?? 0 })}
              </Button>
            </CardContent>
          </Card>

          {fleetConfigsQuery.isLoading ? (
            <div className="flex h-48 items-center justify-center">
              <Spinner size="lg" className="text-[var(--accent-primary)]" />
            </div>
          ) : (fleetConfigsQuery.data ?? []).length === 0 ? (
            <Card>
              <CardContent className="py-12 text-center text-sm text-[var(--ink-muted)]">
                {t('mig.fleet.empty')}
              </CardContent>
            </Card>
          ) : (
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
              {(fleetConfigsQuery.data ?? []).map((entry) => (
                <Card key={entry.node_id}>
                  <CardHeader className="pb-2">
                    <div className="flex items-center gap-2">
                      <span
                        className="rounded-md px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase text-white"
                        style={{ backgroundColor: getProtocolColor(entry.protocol) }}
                      >
                        {entry.protocol}
                      </span>
                      <CardTitle className="text-sm tabular-nums">
                        #{entry.node_id} {entry.node_name}
                      </CardTitle>
                    </div>
                    <div className="flex items-center gap-1">
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={async () => {
                          if (await copyToClipboard(entry.content)) {
                            setCopiedFleetNodeId(entry.node_id);
                            toast.success(t('mig.fleet.toastCopied'));
                            window.setTimeout(() => {
                              setCopiedFleetNodeId((cur) =>
                                cur === entry.node_id ? null : cur,
                              );
                            }, 1600);
                          }
                        }}
                        leftIcon={
                          copiedFleetNodeId === entry.node_id ? (
                            <Check className="h-3.5 w-3.5 text-emerald-500" />
                          ) : (
                            <Copy className="h-3.5 w-3.5" />
                          )
                        }
                      >
                        {copiedFleetNodeId === entry.node_id
                          ? t('nodes.configModal.copiedBtn')
                          : t('common.copy')}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => downloadTextFile(entry.filename, entry.content)}
                        leftIcon={<Download className="h-3.5 w-3.5" />}
                      >
                        {t('mig.fleet.saveFile')}
                      </Button>
                    </div>
                  </CardHeader>
                  <CardContent>
                    <pre className="max-h-64 overflow-auto rounded-xl bg-slate-950 p-3.5 font-mono text-xs leading-relaxed text-slate-100">
                      {entry.content}
                    </pre>
                  </CardContent>
                </Card>
              ))}
            </div>
          )}
        </div>
      ) : null}
    </div>
  );
}
