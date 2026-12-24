import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import { ArrowDown, ArrowUp, Database, HelpCircle, Info, Server } from 'lucide-react';
import { useT } from '@/i18n';
import { getTrafficUsage } from '@/api/portal';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  DataTable,
  StatCard,
  Tabs,
  formatBytes,
  formatDate,
  type DataTableColumn,
} from '@/components/ui';
import type { TrafficLogEntryDTO } from '@/types/portal';

export function TrafficPage() {
  const { t, locale } = useT();
  const [days, setDays] = useState<'7' | '14' | '30'>('30');
  const [chartMode, setChartMode] = useState<'area' | 'bar'>('area');

  const numericDays = Number(days);

  const usageQuery = useQuery({
    queryKey: ['portal', 'usage', numericDays],
    queryFn: () => getTrafficUsage(numericDays),
  });

  const logs = usageQuery.data ?? [];

  const totals = useMemo(() => {
    let actualUp = 0;
    let actualDown = 0;
    let deducted = 0;
    for (const row of logs) {
      const rate = row.server_rate > 0 ? row.server_rate : 1;
      actualUp += row.u / rate;
      actualDown += row.d / rate;
      deducted += row.u + row.d;
    }
    return { actualUp, actualDown, deducted };
  }, [logs]);

  const chartData = useMemo(() => {
    return [...logs]
      .sort((a, b) => a.record_at - b.record_at)
      .map((row) => {
        const rate = row.server_rate > 0 ? row.server_rate : 1;
        return {
          date: formatDate(row.record_at, locale),
          uploadGb: Number((row.u / rate / (1024 * 1024 * 1024)).toFixed(3)),
          downloadGb: Number((row.d / rate / (1024 * 1024 * 1024)).toFixed(3)),
          deductedGb: Number(((row.u + row.d) / (1024 * 1024 * 1024)).toFixed(3)),
        };
      });
  }, [logs, locale]);

  const columns: DataTableColumn<TrafficLogEntryDTO>[] = [
    {
      key: 'record_at',
      header: t('traffic.recordTime'),
      sortable: true,
      render: (row) => (
        <span className="font-medium text-[var(--ink-primary)] tabular-nums">
          {formatDate(row.record_at, locale)}
        </span>
      ),
    },
    {
      key: 'actual_u',
      header: t('traffic.actualUpload'),
      align: 'right',
      sortable: true,
      sortValue: (r) => r.u / (r.server_rate || 1),
      render: (row) => formatBytes(row.u / (row.server_rate || 1)),
    },
    {
      key: 'actual_d',
      header: t('traffic.actualDownload'),
      align: 'right',
      sortable: true,
      sortValue: (r) => r.d / (r.server_rate || 1),
      render: (row) => formatBytes(row.d / (row.server_rate || 1)),
    },
    {
      key: 'server_rate',
      header: t('traffic.multiplier'),
      align: 'center',
      sortable: true,
      render: (row) => <Badge variant="neutral">{Number(row.server_rate || 1).toFixed(2)}x</Badge>,
    },
    {
      key: 'deducted',
      header: (
        <span className="inline-flex items-center gap-1" title={t('traffic.formulaTooltip')}>
          {t('traffic.deducted')}
          <HelpCircle className="h-3 w-3 opacity-60" />
        </span>
      ),
      align: 'right',
      sortable: true,
      sortValue: (r) => r.u + r.d,
      render: (row) => (
        <span className="font-semibold text-[var(--ink-primary)] tabular-nums">
          {formatBytes(row.u + row.d)}
        </span>
      ),
    },
  ];

  const tooltipStyles = {
    contentStyle: {
      backgroundColor: 'var(--surface-elevated)',
      borderColor: 'var(--border-default)',
      borderRadius: '10px',
      fontSize: '12px',
      color: 'var(--ink-primary)',
      boxShadow: 'var(--shadow-elevated)',
    },
    labelStyle: {
      color: 'var(--ink-primary)',
      fontWeight: 600,
      marginBottom: '4px',
    },
    itemStyle: {
      color: 'var(--ink-secondary)',
    },
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
            {t('traffic.title')}
          </h1>
          <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('traffic.subtitle')}</p>
        </div>

        <Tabs
          value={days}
          onChange={setDays}
          items={[
            { key: '7', label: t('traffic.daysRange', { days: 7 }) },
            { key: '14', label: t('traffic.daysRange', { days: 14 }) },
            { key: '30', label: t('traffic.daysRange', { days: 30 }) },
          ]}
        />
      </div>

      <div className="flex items-center gap-2.5 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] px-4 py-2.5 text-xs text-[var(--ink-secondary)]">
        <Info className="h-4 w-4 shrink-0 text-[var(--ink-muted)]" />
        <span>{t('traffic.retentionNote')}</span>
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <StatCard
          title={t('traffic.totalUpload')}
          value={formatBytes(totals.actualUp)}
          icon={<ArrowUp className="h-4 w-4" />}
        />
        <StatCard
          title={t('traffic.totalDownload')}
          value={formatBytes(totals.actualDown)}
          icon={<ArrowDown className="h-4 w-4" />}
        />
        <StatCard
          title={t('traffic.totalDeducted')}
          value={formatBytes(totals.deducted)}
          icon={<Database className="h-4 w-4" />}
        />
      </div>

      {chartData.length > 0 ? (
        <Card>
          <CardHeader>
            <CardTitle>{t('traffic.chartTitle')} (GB)</CardTitle>
            <Tabs
              value={chartMode}
              onChange={setChartMode}
              items={[
                { key: 'area', label: t('traffic.chartArea') },
                { key: 'bar', label: t('traffic.chartBar') },
              ]}
            />
          </CardHeader>
          <CardContent>
            <div className="h-72 w-full">
              <ResponsiveContainer width="100%" height="100%">
                {chartMode === 'area' ? (
                  <AreaChart data={chartData} margin={{ top: 8, right: 12, left: 0, bottom: 0 }}>
                    <defs>
                      <linearGradient id="dlGrad" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="5%" stopColor="#3b82f6" stopOpacity={0.26} />
                        <stop offset="95%" stopColor="#3b82f6" stopOpacity={0} />
                      </linearGradient>
                      <linearGradient id="ulGrad" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="5%" stopColor="#22c55e" stopOpacity={0.22} />
                        <stop offset="95%" stopColor="#22c55e" stopOpacity={0} />
                      </linearGradient>
                    </defs>
                    <CartesianGrid
                      strokeDasharray="3 3"
                      vertical={false}
                      stroke="var(--border-default)"
                    />
                    <XAxis
                      dataKey="date"
                      axisLine={false}
                      tickLine={false}
                      tick={{ fontSize: 11, fill: 'var(--ink-muted)' }}
                    />
                    <YAxis
                      axisLine={false}
                      tickLine={false}
                      tick={{ fontSize: 11, fill: 'var(--ink-muted)' }}
                      unit=" GB"
                    />
                    <Tooltip {...tooltipStyles} />
                    <Area
                      type="monotone"
                      dataKey="downloadGb"
                      name={t('traffic.actualDownload')}
                      stroke="#3b82f6"
                      fill="url(#dlGrad)"
                      strokeWidth={2}
                    />
                    <Area
                      type="monotone"
                      dataKey="uploadGb"
                      name={t('traffic.actualUpload')}
                      stroke="#22c55e"
                      fill="url(#ulGrad)"
                      strokeWidth={2}
                    />
                  </AreaChart>
                ) : (
                  <BarChart data={chartData} margin={{ top: 8, right: 12, left: 0, bottom: 0 }}>
                    <CartesianGrid
                      strokeDasharray="3 3"
                      vertical={false}
                      stroke="var(--border-default)"
                    />
                    <XAxis
                      dataKey="date"
                      axisLine={false}
                      tickLine={false}
                      tick={{ fontSize: 11, fill: 'var(--ink-muted)' }}
                    />
                    <YAxis
                      axisLine={false}
                      tickLine={false}
                      tick={{ fontSize: 11, fill: 'var(--ink-muted)' }}
                      unit=" GB"
                    />
                    <Tooltip {...tooltipStyles} />
                    <Bar
                      dataKey="deductedGb"
                      name={t('traffic.deducted')}
                      fill="#3b82f6"
                      radius={[5, 5, 0, 0]}
                    />
                  </BarChart>
                )}
              </ResponsiveContainer>
            </div>
          </CardContent>
        </Card>
      ) : null}

      <DataTable
        data={logs}
        columns={columns}
        rowKey={(r, i) => `${r.record_at}-${r.server_rate}-${i}`}
        loading={usageQuery.isLoading}
        clientPageSize={15}
        emptyTitle={t('traffic.noRecords')}
        emptyDescription={t('traffic.noRecordsDesc')}
        emptyAction={
          <Link to="/nodes">
            <Button variant="outline" size="sm" leftIcon={<Server className="h-3.5 w-3.5" />}>
              {t('traffic.viewNodes')}
            </Button>
          </Link>
        }
      />
    </div>
  );
}
