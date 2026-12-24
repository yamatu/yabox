import { useEffect, useState, type ReactNode } from 'react';
import { useMutation } from '@tanstack/react-query';
import { AlertCircle, ChevronDown, Info, KeyRound, Plus, Sparkles, Trash2, X } from 'lucide-react';
import { toast } from 'sonner';
import { generateEchKey, generateRealityKey } from '@/api/console';
import {
  Badge,
  Button,
  Drawer,
  Input,
  Select,
  Switch,
  Tabs,
  Textarea,
  getProtocolColor,
} from '@/components/ui';
import { PROXY_PROTOCOLS, type ProxyProtocolType } from '@/types/common';
import type {
  AnyTlsSettings,
  CertConfig,
  ConsoleHostDTO,
  ConsoleNodeDTO,
  ConsoleNodeSavePayload,
  DynamicRateRule,
  EchSettings,
  HysteriaSettings,
  MieruSettings,
  MultiplexSettings,
  PermissionGroupDTO,
  RealitySettings,
  RouteRuleDTO,
  ShadowsocksSettings,
  TlsSettings,
  TuicSettings,
  UtlsSettings,
} from '@/types/console';
import {
  generateRandomAlphaNum,
  generateRandomHex,
  showErrorToast,
} from './shared';
import {
  getCertModeLabel,
  getProtocolHint,
  getRouteActionBadgeLabel,
  useInfraT,
} from './consoleI18nInfra';

interface NodeValidationErrors {
  name?: string;
  host?: string;
  port?: string;
  serverPort?: string;
  groupIds?: string;
  networkSettings?: string;
  customOutbounds?: string;
  customRoutes?: string;
}

function isValidClientPortSpec(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) return false;
  if (/^\d+$/.test(trimmed)) {
    const p = Number(trimmed);
    return p >= 1 && p <= 65535;
  }
  const rangeMatch = trimmed.match(/^(\d+)\s*-\s*(\d+)$/);
  if (rangeMatch) {
    const start = Number(rangeMatch[1]);
    const end = Number(rangeMatch[2]);
    return start >= 1 && end <= 65535 && start <= end;
  }
  return false;
}

const SS_CIPHERS = [
  'aes-128-gcm',
  'aes-192-gcm',
  'aes-256-gcm',
  'chacha20-ietf-poly1305',
  '2022-blake3-aes-128-gcm',
  '2022-blake3-aes-256-gcm',
  '2022-blake3-chacha20-poly1305',
];

const NETWORK_PRESETS: Record<string, Record<string, unknown>> = {
  tcp: { header: { type: 'none' } },
  ws: { path: '/', headers: { Host: '' } },
  grpc: { serviceName: 'grpc' },
  h2: { path: '/', host: [''] },
  httpupgrade: { path: '/', host: '' },
  xhttp: { path: '/', mode: 'auto', host: '' },
  kcp: { mtu: 1350, tti: 50, header: { type: 'none' } },
};

const DEFAULT_ANYTLS_PADDING = [
  'stop=8',
  '0=30-30',
  '1=100-400',
  '2=400-500,c,500-1000,c,500-1000,c,500-1000,c,500-1000',
  '3=9-9,500-1000',
  '4=500-1000',
  '5=500-1000',
  '6=500-1000',
  '7=500-1000',
];

function defaultProtocolSettings(type: ProxyProtocolType): Record<string, unknown> {
  switch (type) {
    case 'shadowsocks':
      return { cipher: '2022-blake3-aes-128-gcm', plugin: 'none', plugin_opts: '' };
    case 'vmess':
      return { tls: 0, tls_settings: {}, network: 'tcp', network_settings: {} };
    case 'vless':
      return {
        tls: 2,
        tls_settings: {},
        reality_settings: { server_port: 443, fingerprint: 'chrome' },
        network: 'tcp',
        network_settings: {},
        flow: 'xtls-rprx-vision',
        encryption: { enabled: false },
      };
    case 'trojan':
      return { tls: 1, tls_settings: {}, network: 'tcp', network_settings: {} };
    case 'hysteria':
      return {
        version: 2,
        obfs: { open: false, type: 'salamander', password: '' },
        tls: { allow_insecure: false },
        bandwidth: { up: null, down: null },
      };
    case 'tuic':
      return {
        version: 5,
        congestion_control: 'bbr',
        tls: { allow_insecure: false },
        alpn: ['h3'],
        udp_relay_mode: 'native',
      };
    case 'anytls':
      return {
        tls: { allow_insecure: false },
        padding_scheme: [...DEFAULT_ANYTLS_PADDING],
      };
    case 'http':
    case 'naive':
      return { tls: 1, tls_settings: {} };
    case 'mieru':
      return { transport: 'TCP', traffic_pattern: '' };
    case 'socks':
    default:
      return {};
  }
}

interface CollapsibleCardProps {
  title: string;
  badge?: ReactNode;
  headerRight?: ReactNode;
  defaultOpen?: boolean;
  children: ReactNode;
}

function CollapsibleCard({
  title,
  badge,
  headerRight,
  defaultOpen = true,
  children,
}: CollapsibleCardProps) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/30">
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
        <button
          type="button"
          onClick={() => setOpen((v) => !v)}
          className="flex min-w-0 flex-1 items-center gap-2 text-left cursor-pointer"
        >
          <ChevronDown
            className={`h-4 w-4 shrink-0 text-[var(--ink-muted)] transition-transform duration-150 ${
              open ? '' : '-rotate-90'
            }`}
          />
          <span className="text-xs font-semibold tracking-wide text-[var(--ink-primary)]">
            {title}
          </span>
          {badge}
        </button>
        {headerRight ? <div className="flex items-center gap-2">{headerRight}</div> : null}
      </div>
      {open ? (
        <div className="space-y-4 border-t border-[var(--border-default)] px-4 py-4">
          {children}
        </div>
      ) : null}
    </div>
  );
}

interface LocalizedTagInputProps {
  label: string;
  value: string[];
  onChange: (next: string[]) => void;
  placeholder: string;
  addLabel: string;
  removeAria: (tag: string) => string;
  suggestions?: string[];
}

function LocalizedTagInput({
  label,
  value,
  onChange,
  placeholder,
  addLabel,
  removeAria,
  suggestions,
}: LocalizedTagInputProps) {
  const [draft, setDraft] = useState('');

  const addTag = (raw: string) => {
    const trimmed = raw.trim();
    if (!trimmed) return;
    if (!value.includes(trimmed)) {
      onChange([...value, trimmed]);
    }
    setDraft('');
  };

  return (
    <div className="space-y-1.5">
      <label className="block text-sm font-medium text-[var(--ink-primary)]">{label}</label>
      <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] p-2 focus-within:border-[var(--accent-primary)] focus-within:ring-2 focus-within:ring-[var(--accent-primary)]/20">
        {value.map((tag) => (
          <Badge key={tag} variant="primary" size="sm" className="gap-1 pr-1">
            <span>{tag}</span>
            <button
              type="button"
              onClick={() => onChange(value.filter((x) => x !== tag))}
              className="rounded-full p-0.5 hover:bg-[var(--accent-primary)]/20 cursor-pointer"
              aria-label={removeAria(tag)}
            >
              <X className="h-3 w-3" />
            </button>
          </Badge>
        ))}
        <div className="flex min-w-[140px] flex-1 items-center gap-1">
          <input
            type="text"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ',') {
                e.preventDefault();
                addTag(draft);
              } else if (e.key === 'Backspace' && !draft && value.length > 0) {
                onChange(value.slice(0, -1));
              }
            }}
            placeholder={placeholder}
            className="h-7 w-full bg-transparent px-1 text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] focus:outline-none"
          />
          {draft.trim() ? (
            <Button
              size="sm"
              variant="ghost"
              onClick={() => addTag(draft)}
              className="h-7 px-2"
              leftIcon={<Plus className="h-3 w-3" />}
            >
              {addLabel}
            </Button>
          ) : null}
        </div>
      </div>
      {suggestions && suggestions.length > 0 ? (
        <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
          {suggestions.map((s) => (
            <button
              key={s}
              type="button"
              onClick={() => addTag(s)}
              className="rounded-md border border-[var(--border-default)] bg-[var(--surface-subtle)] px-2 py-0.5 text-[11px] text-[var(--ink-secondary)] transition-colors hover:border-[var(--accent-primary)]/50 hover:text-[var(--accent-primary)] cursor-pointer"
            >
              + {s}
            </button>
          ))}
        </div>
      ) : null}
    </div>
  );
}

export interface NodeEditorDrawerProps {
  open: boolean;
  onClose: () => void;
  node: ConsoleNodeDTO | null;
  defaultMachineId?: number | null;
  groups: PermissionGroupDTO[];
  routes: RouteRuleDTO[];
  hosts: ConsoleHostDTO[];
  allNodes: ConsoleNodeDTO[];
  saving: boolean;
  onSave: (payload: ConsoleNodeSavePayload) => void;
}

export function NodeEditorDrawer({
  open,
  onClose,
  node,
  defaultMachineId,
  groups,
  routes,
  hosts,
  allNodes,
  saving,
  onSave,
}: NodeEditorDrawerProps) {
  const { t, isZh } = useInfraT();
  const [drawerTab, setDrawerTab] = useState<'basic' | 'protocol' | 'advanced'>('basic');

  // Basic fields
  const [type, setType] = useState<ProxyProtocolType>('vless');
  const [name, setName] = useState('');
  const [code, setCode] = useState('');
  const [host, setHost] = useState('');
  const [port, setPort] = useState('443');
  const [serverPort, setServerPort] = useState('443');
  const [rate, setRate] = useState('1');
  const [trafficLimit, setTrafficLimit] = useState('0');
  const [tags, setTags] = useState<string[]>([]);
  const [groupIds, setGroupIds] = useState<number[]>([]);
  const [routeIds, setRouteIds] = useState<number[]>([]);
  const [machineId, setMachineId] = useState<string>('');
  const [parentId, setParentId] = useState<string>('');
  const [show, setShow] = useState(true);
  const [enabled, setEnabled] = useState(true);
  const [banned, setBanned] = useState(false);

  // Dynamic rate
  const [dynamicRate, setDynamicRate] = useState(false);
  const [rateRanges, setRateRanges] = useState<DynamicRateRule[]>([]);

  // Protocol settings
  const [ps, setPs] = useState<Record<string, unknown>>({});
  const [networkSettingsText, setNetworkSettingsText] = useState('{}');

  // Advanced
  const [certConfig, setCertConfig] = useState<CertConfig>({ cert_mode: 'none' });
  const [dnsEnvText, setDnsEnvText] = useState('');
  const [multiplex, setMultiplex] = useState<MultiplexSettings>({
    enabled: false,
    protocol: 'smux',
    max_connections: 4,
    padding: false,
    brutal: { enabled: false, up_mbps: 100, down_mbps: 100 },
  });
  const [customOutboundsText, setCustomOutboundsText] = useState('[]');
  const [customRoutesText, setCustomRoutesText] = useState('[]');
  const [errors, setErrors] = useState<NodeValidationErrors>({});

  const clearError = (field: keyof NodeValidationErrors) => {
    setErrors((prev) => {
      if (!prev[field]) return prev;
      const next = { ...prev };
      delete next[field];
      return next;
    });
  };

  const fingerprints = [
    { value: 'chrome', label: 'Chrome' },
    { value: 'firefox', label: 'Firefox' },
    { value: 'safari', label: 'Safari' },
    { value: 'ios', label: 'iOS' },
    { value: 'edge', label: 'Edge' },
    { value: 'random', label: t('nodeEditor.fp.random') },
  ];

  const ssPlugins = [
    { value: 'none', label: t('nodeEditor.ss.pluginNone') },
    { value: 'obfs', label: 'simple-obfs (obfs=http;obfs-host=...)' },
    { value: 'v2ray-plugin', label: 'v2ray-plugin (mode=websocket;host=...)' },
    { value: 'gost-plugin', label: 'gost-plugin' },
    { value: 'shadow-tls', label: 'shadow-tls' },
    { value: 'restls', label: 'restls' },
    { value: 'kcptun', label: 'kcptun' },
  ];

  useEffect(() => {
    if (!open) return;
    setDrawerTab('basic');
    setErrors({});
    if (node) {
      setType(node.type);
      setName(node.name);
      setCode(node.code ?? '');
      setHost(node.host);
      setPort(String(node.port));
      setServerPort(String(node.server_port));
      setRate(String(node.rate ?? 1));
      setTrafficLimit(String(node.traffic_limit ?? 0));
      setTags(node.tags ?? []);
      setGroupIds(node.group_ids ?? []);
      setRouteIds(node.route_ids ?? []);
      setMachineId(node.machine_id ? String(node.machine_id) : '');
      setParentId(node.parent_id ? String(node.parent_id) : '');
      setShow(node.show);
      setEnabled(node.enabled);
      setBanned(Boolean(node.banned));
      setDynamicRate(Boolean(node.dynamic_rate));
      setRateRanges(node.rate_time_ranges ?? []);

      const rawPs = (node.protocol_settings ?? {}) as Record<string, unknown>;
      setPs(rawPs);
      setNetworkSettingsText(JSON.stringify(rawPs.network_settings ?? {}, null, 2));
      const mux = rawPs.multiplex as MultiplexSettings | undefined;
      setMultiplex(
        mux ?? {
          enabled: false,
          protocol: 'smux',
          max_connections: 4,
          padding: false,
          brutal: { enabled: false, up_mbps: 100, down_mbps: 100 },
        },
      );

      const cc = node.cert_config ?? { cert_mode: 'none' };
      setCertConfig(cc);
      if (cc.dns_env && typeof cc.dns_env === 'object') {
        setDnsEnvText(
          Object.entries(cc.dns_env)
            .map(([k, v]) => `${k}=${v}`)
            .join('\n'),
        );
      } else {
        setDnsEnvText(typeof cc.dns_env === 'string' ? cc.dns_env : '');
      }
      setCustomOutboundsText(JSON.stringify(node.custom_outbounds ?? [], null, 2));
      setCustomRoutesText(JSON.stringify(node.custom_routes ?? [], null, 2));
    } else {
      const defType: ProxyProtocolType = 'vless';
      setType(defType);
      setName('');
      setCode('');
      setHost('');
      setPort('443');
      setServerPort('443');
      setRate('1');
      setTrafficLimit('0');
      setTags([]);
      setGroupIds(groups.length > 0 ? [groups[0].id] : []);
      setRouteIds([]);
      setMachineId(defaultMachineId ? String(defaultMachineId) : '');
      setParentId('');
      setShow(true);
      setEnabled(true);
      setBanned(false);
      setDynamicRate(false);
      setRateRanges([]);
      const defPs = defaultProtocolSettings(defType);
      setPs(defPs);
      setNetworkSettingsText('{}');
      setCertConfig({ cert_mode: 'none' });
      setDnsEnvText('');
      setMultiplex({
        enabled: false,
        protocol: 'smux',
        max_connections: 4,
        padding: false,
        brutal: { enabled: false, up_mbps: 100, down_mbps: 100 },
      });
      setCustomOutboundsText('[]');
      setCustomRoutesText('[]');
    }
  }, [open, node, defaultMachineId, groups]);

  const handleTypeChange = (nextType: ProxyProtocolType) => {
    setType(nextType);
    const defPs = defaultProtocolSettings(nextType);
    setPs(defPs);
    setNetworkSettingsText(JSON.stringify(defPs.network_settings ?? {}, null, 2));
  };

  const echKeyMut = useMutation({
    mutationFn: generateEchKey,
    onSuccess: (res) => {
      const tlsKey =
        type === 'hysteria' || type === 'tuic' || type === 'anytls' ? 'tls' : 'tls_settings';
      const curTls = (ps[tlsKey] as TlsSettings | undefined) ?? {};
      setPs((prev) => ({
        ...prev,
        [tlsKey]: {
          ...curTls,
          ech: {
            ...(curTls.ech ?? {}),
            enabled: true,
            config: res.config,
            key: res.key,
          },
        },
      }));
      toast.success(t('nodeEditor.toast.echGenerated'));
    },
    onError: (e) => showErrorToast(e, t('nodeEditor.toast.echFail')),
  });

  const realityKeyMut = useMutation({
    mutationFn: generateRealityKey,
    onSuccess: (res) => {
      const cur = (ps.reality_settings as RealitySettings | undefined) ?? {};
      setPs((prev) => ({
        ...prev,
        reality_settings: {
          ...cur,
          private_key: res.private_key,
          public_key: res.public_key,
          short_id: res.short_id || cur.short_id || generateRandomHex(4),
        },
      }));
      toast.success(t('nodeEditor.toast.realityGenerated'));
    },
    onError: (e) => showErrorToast(e, t('nodeEditor.toast.realityFail')),
  });

  const toggleIdInList = (list: number[], id: number, setter: (next: number[]) => void) => {
    setter(list.includes(id) ? list.filter((x) => x !== id) : [...list, id]);
  };

  const updateTls = (tlsKey: 'tls_settings' | 'tls', patch: Partial<TlsSettings>) => {
    const cur = (ps[tlsKey] as TlsSettings | undefined) ?? {};
    setPs((prev) => ({ ...prev, [tlsKey]: { ...cur, ...patch } }));
  };

  const updateUtls = (tlsKey: 'tls_settings' | 'tls', patch: Partial<UtlsSettings>) => {
    const cur = (ps[tlsKey] as TlsSettings | undefined) ?? {};
    const curUtls = cur.utls ?? { enabled: false, fingerprint: 'chrome' };
    updateTls(tlsKey, { utls: { ...curUtls, ...patch } });
  };

  const updateEch = (tlsKey: 'tls_settings' | 'tls', patch: Partial<EchSettings>) => {
    const cur = (ps[tlsKey] as TlsSettings | undefined) ?? {};
    const curEch = cur.ech ?? { enabled: false };
    updateTls(tlsKey, { ech: { ...curEch, ...patch } });
  };

  const updateReality = (patch: Partial<RealitySettings>) => {
    const cur = (ps.reality_settings as RealitySettings | undefined) ?? {};
    setPs((prev) => ({ ...prev, reality_settings: { ...cur, ...patch } }));
  };

  const handleSubmit = () => {
    const nextErrors: NodeValidationErrors = {};
    if (!name.trim()) {
      nextErrors.name = t('nodeEditor.err.nameRequired');
    }
    if (!host.trim()) {
      nextErrors.host = t('nodeEditor.err.hostRequired');
    }
    if (!isValidClientPortSpec(port)) {
      nextErrors.port = t('nodeEditor.err.portInvalid');
    }
    const listenPortNum = Number(serverPort);
    if (!Number.isInteger(listenPortNum) || listenPortNum < 1 || listenPortNum > 65535) {
      nextErrors.serverPort = t('nodeEditor.err.listenPortInvalid');
    }
    if (groups.length > 0 && groupIds.length === 0) {
      nextErrors.groupIds = t('nodeEditor.err.groupsRequired');
    }

    let parsedNetSettings: Record<string, unknown> = {};
    if (type === 'vmess' || type === 'vless' || type === 'trojan') {
      try {
        const parsed = networkSettingsText.trim()
          ? (JSON.parse(networkSettingsText) as unknown)
          : {};
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
          throw new Error('must be object');
        }
        parsedNetSettings = parsed as Record<string, unknown>;
      } catch {
        nextErrors.networkSettings = t('nodeEditor.err.netSettingsJson');
      }
    }

    let parsedOutbounds: unknown[] = [];
    let parsedRoutes: unknown[] = [];
    try {
      parsedOutbounds = customOutboundsText.trim()
        ? (JSON.parse(customOutboundsText) as unknown[])
        : [];
      if (!Array.isArray(parsedOutbounds)) throw new Error('must be array');
    } catch {
      nextErrors.customOutbounds = t('nodeEditor.err.outboundsJson');
    }
    try {
      parsedRoutes = customRoutesText.trim() ? (JSON.parse(customRoutesText) as unknown[]) : [];
      if (!Array.isArray(parsedRoutes)) throw new Error('must be array');
    } catch {
      nextErrors.customRoutes = t('nodeEditor.err.routesJson');
    }

    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors);
      const hasBasicErr = Boolean(
        nextErrors.name ||
          nextErrors.host ||
          nextErrors.port ||
          nextErrors.serverPort ||
          nextErrors.groupIds,
      );
      if (hasBasicErr) {
        setDrawerTab('basic');
      } else if (nextErrors.networkSettings) {
        setDrawerTab('protocol');
      } else {
        setDrawerTab('advanced');
      }
      toast.error(
        nextErrors.name ||
          nextErrors.host ||
          nextErrors.port ||
          nextErrors.serverPort ||
          nextErrors.groupIds ||
          nextErrors.networkSettings ||
          nextErrors.customOutbounds ||
          nextErrors.customRoutes ||
          t('nodeEditor.err.nameHostRequired'),
      );
      return;
    }

    setErrors({});

    const finalPs: Record<string, unknown> = { ...ps };
    if (type === 'vmess' || type === 'vless' || type === 'trojan') {
      finalPs.network_settings = parsedNetSettings;
      if (multiplex.enabled) {
        finalPs.multiplex = multiplex;
      } else {
        delete finalPs.multiplex;
      }
    }

    const dnsEnvObj: Record<string, string> = {};
    if (certConfig.cert_mode === 'dns' && dnsEnvText.trim()) {
      for (const line of dnsEnvText.split('\n')) {
        const idx = line.indexOf('=');
        if (idx > 0) {
          dnsEnvObj[line.slice(0, idx).trim()] = line.slice(idx + 1).trim();
        }
      }
    }

    const finalCert: CertConfig | null =
      certConfig.cert_mode === 'none'
        ? null
        : {
            ...certConfig,
            dns_env: certConfig.cert_mode === 'dns' ? dnsEnvObj : undefined,
          };

    const parsedPort = /^\d+$/.test(port.trim()) ? Number(port.trim()) : port.trim();

    onSave({
      id: node?.id,
      type,
      name: name.trim(),
      code: code.trim() || null,
      host: host.trim(),
      port: parsedPort,
      server_port: Number(serverPort) || 443,
      parent_id: parentId ? Number(parentId) : null,
      machine_id: machineId ? Number(machineId) : null,
      group_ids: groupIds,
      route_ids: routeIds,
      tags,
      rate: Number(rate) || 0,
      dynamic_rate: dynamicRate,
      rate_time_ranges: dynamicRate ? rateRanges : [],
      show,
      enabled,
      banned,
      traffic_limit: Number(trafficLimit) || 0,
      protocol_settings: finalPs,
      cert_config: finalCert,
      custom_outbounds: parsedOutbounds,
      custom_routes: parsedRoutes,
    });
  };

  const renderTlsBlock = (tlsKey: 'tls_settings' | 'tls', allowUtls: boolean) => {
    const tlsObj = (ps[tlsKey] as TlsSettings | undefined) ?? {};
    const utlsObj = tlsObj.utls ?? { enabled: false, fingerprint: 'chrome' };
    const echObj = tlsObj.ech ?? { enabled: false };

    return (
      <CollapsibleCard title={t('nodeEditor.tls.title')} defaultOpen>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Input
            label={t('nodeEditor.tls.sni')}
            value={tlsObj.server_name ?? ''}
            onChange={(e) => updateTls(tlsKey, { server_name: e.target.value })}
            placeholder={t('nodeEditor.tls.sniPlaceholder')}
          />
          <div className="flex items-end pb-2">
            <Switch
              checked={Boolean(tlsObj.allow_insecure)}
              onChange={(v) => updateTls(tlsKey, { allow_insecure: v })}
              label={t('nodeEditor.tls.allowInsecure')}
            />
          </div>
        </div>

        {allowUtls ? (
          <div className="space-y-3 border-t border-[var(--border-default)] pt-3">
            <Switch
              checked={Boolean(utlsObj.enabled)}
              onChange={(v) => updateUtls(tlsKey, { enabled: v })}
              label={t('nodeEditor.tls.utlsEnable')}
            />
            {utlsObj.enabled ? (
              <Select
                label={t('nodeEditor.tls.utlsFingerprint')}
                value={utlsObj.fingerprint ?? 'chrome'}
                onChange={(e) => updateUtls(tlsKey, { fingerprint: e.target.value })}
                options={fingerprints}
              />
            ) : null}
          </div>
        ) : null}

        <div className="space-y-3 border-t border-[var(--border-default)] pt-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Switch
              checked={Boolean(echObj.enabled)}
              onChange={(v) => updateEch(tlsKey, { enabled: v })}
              label={t('nodeEditor.tls.echEnable')}
              className="flex-1"
            />
            <Button
              size="sm"
              variant="outline"
              loading={echKeyMut.isPending}
              onClick={() => echKeyMut.mutate()}
              leftIcon={<KeyRound className="h-3.5 w-3.5" />}
            >
              {t('nodeEditor.tls.echGen')}
            </Button>
          </div>
          {echObj.enabled ? (
            <div className="space-y-3">
              <Input
                label={t('nodeEditor.tls.echQuerySni')}
                value={echObj.query_server_name ?? ''}
                onChange={(e) => updateEch(tlsKey, { query_server_name: e.target.value })}
                placeholder={t('nodeEditor.tls.echQuerySniPlaceholder')}
              />
              <Textarea
                label={t('nodeEditor.tls.echConfigPem')}
                rows={3}
                value={echObj.config ?? ''}
                onChange={(e) => updateEch(tlsKey, { config: e.target.value })}
                className="font-mono text-xs"
              />
              <Textarea
                label={t('nodeEditor.tls.echKeyPem')}
                rows={3}
                value={echObj.key ?? ''}
                onChange={(e) => updateEch(tlsKey, { key: e.target.value })}
                className="font-mono text-xs"
              />
            </div>
          ) : null}
        </div>
      </CollapsibleCard>
    );
  };

  const renderRealityBlock = () => {
    const r = (ps.reality_settings as RealitySettings | undefined) ?? {};
    return (
      <CollapsibleCard
        title={t('nodeEditor.reality.title')}
        defaultOpen
        headerRight={
          <>
            <Button
              size="sm"
              variant="primary"
              loading={realityKeyMut.isPending}
              onClick={() => realityKeyMut.mutate()}
              leftIcon={<KeyRound className="h-3.5 w-3.5" />}
            >
              {t('nodeEditor.reality.genKey')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => updateReality({ short_id: generateRandomHex(4) })}
              leftIcon={<Sparkles className="h-3.5 w-3.5" />}
            >
              {t('nodeEditor.reality.genShortId')}
            </Button>
          </>
        }
      >
        <div className="flex items-start gap-2 rounded-lg border border-[var(--accent-primary)]/20 bg-[var(--accent-soft)]/50 px-3 py-2 text-xs leading-relaxed text-[var(--ink-secondary)]">
          <Sparkles className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--accent-primary)]" />
          <span>{t('nodeEditor.reality.guide')}</span>
        </div>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Input
            label={t('nodeEditor.reality.destSni')}
            value={r.server_name ?? ''}
            onChange={(e) => updateReality({ server_name: e.target.value })}
            placeholder="www.apple.com"
          />
          <Input
            label={t('nodeEditor.reality.destPort')}
            type="number"
            value={String(r.server_port ?? 443)}
            onChange={(e) => updateReality({ server_port: Number(e.target.value) || 443 })}
          />
          <Input
            label={t('nodeEditor.reality.privateKey')}
            value={r.private_key ?? ''}
            onChange={(e) => updateReality({ private_key: e.target.value })}
            className="font-mono text-xs"
          />
          <Input
            label={t('nodeEditor.reality.publicKey')}
            value={r.public_key ?? ''}
            onChange={(e) => updateReality({ public_key: e.target.value })}
            className="font-mono text-xs"
          />
          <Input
            label={t('nodeEditor.reality.shortId')}
            value={r.short_id ?? ''}
            onChange={(e) => updateReality({ short_id: e.target.value })}
            className="font-mono text-xs"
          />
          <Select
            label={t('nodeEditor.reality.fingerprint')}
            value={r.fingerprint ?? 'chrome'}
            onChange={(e) => updateReality({ fingerprint: e.target.value })}
            options={fingerprints}
          />
        </div>
        <Switch
          checked={Boolean(r.allow_insecure)}
          onChange={(v) => updateReality({ allow_insecure: v })}
          label={t('nodeEditor.tls.allowInsecure')}
        />
      </CollapsibleCard>
    );
  };

  const renderTransportBlock = (networks: string[]) => {
    const net = String(ps.network ?? 'tcp');
    return (
      <CollapsibleCard
        title={t('nodeEditor.transport.title')}
        badge={
          <Badge variant="neutral" size="sm" className="font-mono uppercase">
            {net}
          </Badge>
        }
        defaultOpen
      >
        <div className="flex flex-wrap items-end justify-between gap-3">
          <Select
            label={t('nodeEditor.transport.network')}
            value={net}
            onChange={(e) => {
              const nextNet = e.target.value;
              setPs((prev) => ({ ...prev, network: nextNet }));
              const preset = NETWORK_PRESETS[nextNet] ?? {};
              setNetworkSettingsText(JSON.stringify(preset, null, 2));
            }}
            options={networks.map((n) => ({ value: n, label: n.toUpperCase() }))}
            containerClassName="min-w-[180px]"
          />
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              const preset = NETWORK_PRESETS[net] ?? {};
              setNetworkSettingsText(JSON.stringify(preset, null, 2));
            }}
          >
            {t('nodeEditor.transport.insertPreset', { net: net.toUpperCase() })}
          </Button>
        </div>
        <Textarea
          label={t('nodeEditor.transport.settingsJson')}
          rows={6}
          value={networkSettingsText}
          error={errors.networkSettings}
          onChange={(e) => {
            setNetworkSettingsText(e.target.value);
            clearError('networkSettings');
          }}
          className="font-mono text-xs"
        />
      </CollapsibleCard>
    );
  };

  const basicErrorCount = [
    errors.name,
    errors.host,
    errors.port,
    errors.serverPort,
    errors.groupIds,
  ].filter(Boolean).length;
  const protocolErrorCount = errors.networkSettings ? 1 : 0;
  const advancedErrorCount = [errors.customOutbounds, errors.customRoutes].filter(Boolean).length;

  return (
    <Drawer
      open={open}
      onClose={onClose}
      size="xl"
      title={
        node
          ? t('nodeEditor.editTitle', { id: node.id, name: node.name })
          : t('nodeEditor.createTitle')
      }
      description={t('nodeEditor.description')}
      headerExtra={
        <span
          className="inline-flex items-center rounded-md px-2 py-0.5 font-mono text-[11px] font-semibold uppercase text-white"
          style={{ backgroundColor: getProtocolColor(type) }}
        >
          {type}
        </span>
      }
      footer={
        <>
          <Button variant="outline" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button loading={saving} onClick={handleSubmit}>
            {node ? t('nodeEditor.saveUpdate') : t('nodeEditor.saveCreate')}
          </Button>
        </>
      }
    >
      <div className="space-y-5">
        <Tabs
          value={drawerTab}
          onChange={setDrawerTab}
          items={[
            {
              key: 'basic',
              label: t('nodeEditor.tab.basic'),
              badge: basicErrorCount > 0 ? `!${basicErrorCount}` : undefined,
            },
            {
              key: 'protocol',
              label: t('nodeEditor.tab.protocol', { proto: type.toUpperCase() }),
              badge: protocolErrorCount > 0 ? `!${protocolErrorCount}` : undefined,
            },
            {
              key: 'advanced',
              label: t('nodeEditor.tab.advanced'),
              badge:
                advancedErrorCount > 0
                  ? `!${advancedErrorCount}`
                  : certConfig.cert_mode !== 'none' || multiplex.enabled
                    ? t('common.active')
                    : undefined,
            },
          ]}
        />

        {/* TAB 1: Basic */}
        {drawerTab === 'basic' ? (
          <div className="space-y-5">
            <div className="space-y-2.5 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
              <div className="text-sm font-medium text-[var(--ink-primary)]">
                {t('nodeEditor.protocolType')}
              </div>
              <div className="flex flex-wrap gap-1.5">
                {PROXY_PROTOCOLS.map((proto) => {
                  const selected = type === proto;
                  const color = getProtocolColor(proto);
                  return (
                    <button
                      key={proto}
                      type="button"
                      onClick={() => handleTypeChange(proto)}
                      className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 font-mono text-xs font-semibold uppercase transition-all cursor-pointer ${
                        selected
                          ? 'border-transparent text-white shadow-sm ring-2 ring-[var(--accent-primary)]/20'
                          : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]'
                      }`}
                      style={selected ? { backgroundColor: color } : undefined}
                    >
                      {!selected ? (
                        <span
                          className="h-1.5 w-1.5 rounded-full"
                          style={{ backgroundColor: color }}
                        />
                      ) : null}
                      <span>{proto}</span>
                    </button>
                  );
                })}
              </div>
              {getProtocolHint(t, type) ? (
                <div className="flex items-start gap-1.5 pt-0.5 text-xs text-[var(--ink-muted)]">
                  <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--accent-primary)]" />
                  <span>{getProtocolHint(t, type)}</span>
                </div>
              ) : null}
            </div>

            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Input
                label={t('nodeEditor.name')}
                required
                value={name}
                error={errors.name}
                onChange={(e) => {
                  setName(e.target.value);
                  clearError('name');
                }}
                placeholder={t('nodeEditor.namePlaceholder')}
              />
              <Input
                label={t('nodeEditor.code')}
                value={code}
                onChange={(e) => setCode(e.target.value)}
                placeholder={t('nodeEditor.codePlaceholder')}
              />
              <Input
                label={t('nodeEditor.host')}
                required
                value={host}
                error={errors.host}
                hint={t('nodeEditor.hostHint')}
                onChange={(e) => {
                  setHost(e.target.value);
                  clearError('host');
                }}
                placeholder={t('nodeEditor.hostPlaceholder')}
              />
              <div className="grid grid-cols-2 gap-2">
                <Input
                  label={t('nodeEditor.clientPort')}
                  required
                  value={port}
                  error={errors.port}
                  hint={t('nodeEditor.clientPortHint')}
                  onChange={(e) => {
                    setPort(e.target.value);
                    clearError('port');
                  }}
                  placeholder={t('nodeEditor.clientPortPlaceholder')}
                  className="pr-16"
                  rightAddon={
                    <button
                      type="button"
                      onClick={() => {
                        if (/^\d+$/.test(port.trim())) {
                          setServerPort(port.trim());
                          clearError('serverPort');
                        }
                      }}
                      className="rounded px-1.5 py-0.5 text-[10px] font-semibold text-[var(--accent-primary)] hover:bg-[var(--accent-soft)] cursor-pointer"
                      title={t('nodeEditor.syncPortTitle')}
                    >
                      {t('nodeEditor.syncPort')}
                    </button>
                  }
                />
                <Input
                  label={t('nodeEditor.listenPort')}
                  required
                  type="number"
                  min={1}
                  max={65535}
                  value={serverPort}
                  error={errors.serverPort}
                  hint={t('nodeEditor.listenPortHint')}
                  onChange={(e) => {
                    setServerPort(e.target.value);
                    clearError('serverPort');
                  }}
                />
              </div>
              <Input
                label={t('nodeEditor.baseRate')}
                type="number"
                step="0.1"
                min={0}
                disabled={Boolean(parentId)}
                value={rate}
                onChange={(e) => setRate(e.target.value)}
                hint={parentId ? t('nodeEditor.baseRateInherited') : t('nodeEditor.baseRateHint')}
              />
              <Input
                label={t('nodeEditor.trafficLimit')}
                type="number"
                min={0}
                value={trafficLimit}
                onChange={(e) => setTrafficLimit(e.target.value)}
              />
              <Select
                label={t('nodeEditor.hostMachine')}
                value={machineId}
                hint={t('nodeEditor.hostMachineHint')}
                onChange={(e) => setMachineId(e.target.value)}
                options={[
                  { value: '', label: t('nodeEditor.standaloneOption') },
                  ...hosts.map((h) => ({
                    value: String(h.id),
                    label: `${h.name} (SID:${h.id})`,
                  })),
                ]}
              />
              <Select
                label={t('nodeEditor.parentNode')}
                value={parentId}
                hint={t('nodeEditor.parentNodeHint')}
                onChange={(e) => setParentId(e.target.value)}
                options={[
                  { value: '', label: t('nodeEditor.parentNone') },
                  ...allNodes
                    .filter((n) => n.id !== node?.id)
                    .map((n) => ({
                      value: String(n.id),
                      label: `#${n.id} ${n.name} (${n.type})`,
                    })),
                ]}
              />
            </div>

            <LocalizedTagInput
              label={t('nodeEditor.tags')}
              value={tags}
              onChange={setTags}
              placeholder={t('nodeEditor.tagsPlaceholder')}
              addLabel={t('common.add')}
              removeAria={(tag) => t('nodeEditor.tagsRemoveAria', { tag })}
              suggestions={
                isZh
                  ? ['IPLC', 'BGP', '流媒体解锁', '低延迟']
                  : ['IPLC', 'BGP', 'Streaming', 'Low-Latency']
              }
            />

            {/* Permission Groups Multi-Select */}
            <div
              className={`space-y-2 rounded-xl border p-3.5 transition-colors ${
                errors.groupIds
                  ? 'border-[var(--status-err)] bg-rose-500/5'
                  : 'border-[var(--border-default)] bg-[var(--surface-subtle)]/25'
              }`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="text-sm font-medium text-[var(--ink-primary)]">
                  {t('nodeEditor.groups')}
                  <span className="ml-0.5 text-[var(--status-err)]">*</span>
                </div>
                <span className="text-xs text-[var(--ink-muted)]">
                  {t('nodeEditor.groupsHint')}
                </span>
              </div>
              {groups.length === 0 ? (
                <p className="text-xs text-[var(--ink-muted)]">{t('nodeEditor.groupsEmpty')}</p>
              ) : (
                <div className="flex flex-wrap gap-2">
                  {groups.map((g) => {
                    const active = groupIds.includes(g.id);
                    return (
                      <button
                        key={g.id}
                        type="button"
                        onClick={() => {
                          toggleIdInList(groupIds, g.id, setGroupIds);
                          clearError('groupIds');
                        }}
                        className={`rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer ${
                          active
                            ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                            : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]'
                        }`}
                      >
                        #{g.id} {g.name}
                      </button>
                    );
                  })}
                </div>
              )}
              {errors.groupIds ? (
                <p className="flex items-center gap-1.5 text-xs font-medium text-[var(--status-err)]">
                  <AlertCircle className="h-3.5 w-3.5 shrink-0" />
                  <span>{errors.groupIds}</span>
                </p>
              ) : null}
            </div>

            {/* Route Rules Multi-Select */}
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="text-sm font-medium text-[var(--ink-primary)]">
                  {t('nodeEditor.routes')}
                </div>
                <span className="text-xs text-[var(--ink-muted)]">
                  {t('nodeEditor.routesHint')}
                </span>
              </div>
              <div className="flex flex-wrap gap-2">
                {routes.length === 0 ? (
                  <span className="text-xs text-[var(--ink-muted)]">
                    {t('nodeEditor.routesEmpty')}
                  </span>
                ) : (
                  routes.map((r) => {
                    const active = routeIds.includes(r.id);
                    return (
                      <button
                        key={r.id}
                        type="button"
                        onClick={() => toggleIdInList(routeIds, r.id, setRouteIds)}
                        className={`rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer ${
                          active
                            ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                            : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)]'
                        }`}
                      >
                        {r.remarks} ({getRouteActionBadgeLabel(t, r.action)})
                      </button>
                    );
                  })
                )}
              </div>
            </div>

            {/* Dynamic Time-of-Day Rate Multipliers */}
            <div className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/30 p-4">
              <div className="flex items-center justify-between gap-2">
                <Switch
                  checked={dynamicRate}
                  onChange={setDynamicRate}
                  label={t('nodeEditor.dynRate')}
                  description={t('nodeEditor.dynRateDesc')}
                  className="flex-1"
                />
                {dynamicRate ? (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() =>
                      setRateRanges((prev) => [
                        ...prev,
                        { start_time: '00:00', end_time: '07:00', multiplier: 0.5 },
                      ])
                    }
                    leftIcon={<Plus className="h-3.5 w-3.5" />}
                  >
                    {t('nodeEditor.dynRateAdd')}
                  </Button>
                ) : null}
              </div>
              {dynamicRate && rateRanges.length > 0 ? (
                <div className="space-y-2 pt-1">
                  {rateRanges.map((rule, idx) => (
                    <div key={idx} className="grid grid-cols-12 items-end gap-2">
                      <Input
                        label={idx === 0 ? t('nodeEditor.dynRateStart') : undefined}
                        type="time"
                        value={rule.start_time}
                        onChange={(e) =>
                          setRateRanges((prev) =>
                            prev.map((r, i) =>
                              i === idx ? { ...r, start_time: e.target.value } : r,
                            ),
                          )
                        }
                        containerClassName="col-span-4"
                      />
                      <Input
                        label={idx === 0 ? t('nodeEditor.dynRateEnd') : undefined}
                        type="time"
                        value={rule.end_time}
                        onChange={(e) =>
                          setRateRanges((prev) =>
                            prev.map((r, i) =>
                              i === idx ? { ...r, end_time: e.target.value } : r,
                            ),
                          )
                        }
                        containerClassName="col-span-4"
                      />
                      <Input
                        label={idx === 0 ? t('nodeEditor.dynRateMultiplier') : undefined}
                        type="number"
                        step="0.1"
                        min={0}
                        value={String(rule.multiplier)}
                        onChange={(e) =>
                          setRateRanges((prev) =>
                            prev.map((r, i) =>
                              i === idx ? { ...r, multiplier: Number(e.target.value) || 0 } : r,
                            ),
                          )
                        }
                        containerClassName="col-span-3"
                      />
                      <div className="col-span-1 flex justify-end pb-1">
                        <Button
                          size="icon"
                          variant="ghost"
                          onClick={() =>
                            setRateRanges((prev) => prev.filter((_, i) => i !== idx))
                          }
                        >
                          <Trash2 className="h-4 w-4 text-rose-500" />
                        </Button>
                      </div>
                    </div>
                  ))}
                </div>
              ) : null}
            </div>

            <div className="grid grid-cols-1 gap-3 border-t border-[var(--border-default)] pt-4 sm:grid-cols-3">
              <Switch checked={show} onChange={setShow} label={t('nodeEditor.visibleInFeeds')} />
              <Switch checked={enabled} onChange={setEnabled} label={t('nodeEditor.agentEnabled')} />
              <Switch checked={banned} onChange={setBanned} label={t('nodeEditor.forceBanned')} />
            </div>
          </div>
        ) : null}

        {/* TAB 2: Protocol-Specific Settings (ALL 11 Protocols) */}
        {drawerTab === 'protocol' ? (
          <div className="space-y-4">
            {type === 'shadowsocks' ? (
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Select
                    label={t('nodeEditor.ss.cipherPreset')}
                    value={
                      SS_CIPHERS.includes(String(ps.cipher ?? ''))
                        ? String(ps.cipher)
                        : '__custom__'
                    }
                    onChange={(e) => {
                      if (e.target.value !== '__custom__') {
                        setPs((prev) => ({ ...prev, cipher: e.target.value }));
                      }
                    }}
                    options={[
                      ...SS_CIPHERS.map((c) => ({ value: c, label: c })),
                      { value: '__custom__', label: t('nodeEditor.ss.cipherCustomOption') },
                    ]}
                  />
                  <Input
                    value={String((ps as Partial<ShadowsocksSettings>).cipher ?? '')}
                    onChange={(e) => setPs((prev) => ({ ...prev, cipher: e.target.value }))}
                    placeholder={t('nodeEditor.ss.cipherCustomPlaceholder')}
                    className="font-mono text-xs"
                  />
                </div>
                <Select
                  label={t('nodeEditor.ss.clientFingerprint')}
                  value={String((ps as Partial<ShadowsocksSettings>).client_fingerprint ?? '')}
                  onChange={(e) =>
                    setPs((prev) => ({ ...prev, client_fingerprint: e.target.value }))
                  }
                  options={[{ value: '', label: t('common.default') }, ...fingerprints]}
                />
                <Select
                  label={t('nodeEditor.ss.plugin')}
                  value={String((ps as Partial<ShadowsocksSettings>).plugin ?? 'none')}
                  onChange={(e) => setPs((prev) => ({ ...prev, plugin: e.target.value }))}
                  options={ssPlugins}
                />
                <Input
                  label={t('nodeEditor.ss.pluginOpts')}
                  value={String((ps as Partial<ShadowsocksSettings>).plugin_opts ?? '')}
                  onChange={(e) => setPs((prev) => ({ ...prev, plugin_opts: e.target.value }))}
                  placeholder="key=value;key2=value2"
                  className="font-mono text-xs"
                />
              </div>
            ) : null}

            {type === 'vmess' ? (
              <>
                <Select
                  label={t('nodeEditor.securityLayer')}
                  value={String(ps.tls ?? 0)}
                  onChange={(e) => setPs((prev) => ({ ...prev, tls: Number(e.target.value) }))}
                  options={[
                    { value: '0', label: t('nodeEditor.securityNone') },
                    { value: '1', label: 'TLS' },
                  ]}
                />
                {Number(ps.tls ?? 0) === 1 ? renderTlsBlock('tls_settings', true) : null}
                {renderTransportBlock(['tcp', 'ws', 'grpc', 'h2', 'httpupgrade', 'xhttp'])}
              </>
            ) : null}

            {type === 'vless' ? (
              <>
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <Select
                    label={t('nodeEditor.securityLayer')}
                    value={String(ps.tls ?? 2)}
                    onChange={(e) => setPs((prev) => ({ ...prev, tls: Number(e.target.value) }))}
                    options={[
                      { value: '0', label: t('nodeEditor.securityNone') },
                      { value: '1', label: 'TLS' },
                      { value: '2', label: 'Reality' },
                    ]}
                  />
                  <Select
                    label={t('nodeEditor.vless.flow')}
                    value={String(ps.flow ?? '')}
                    onChange={(e) => setPs((prev) => ({ ...prev, flow: e.target.value }))}
                    options={[
                      { value: '', label: t('common.none') },
                      { value: 'xtls-rprx-vision', label: 'xtls-rprx-vision' },
                      { value: 'xtls-rprx-direct', label: 'xtls-rprx-direct' },
                      { value: 'xtls-rprx-splice', label: 'xtls-rprx-splice' },
                    ]}
                  />
                </div>
                {Number(ps.tls ?? 0) === 1 ? renderTlsBlock('tls_settings', true) : null}
                {Number(ps.tls ?? 0) === 2 ? renderRealityBlock() : null}
                {renderTransportBlock(['tcp', 'ws', 'grpc', 'h2', 'kcp', 'httpupgrade', 'xhttp'])}
                <CollapsibleCard
                  title={t('nodeEditor.vless.encEnable')}
                  defaultOpen={Boolean(
                    (ps.encryption as { enabled?: boolean } | undefined)?.enabled,
                  )}
                >
                  <Switch
                    checked={Boolean((ps.encryption as { enabled?: boolean } | undefined)?.enabled)}
                    onChange={(v) =>
                      setPs((prev) => ({
                        ...prev,
                        encryption: {
                          ...((prev.encryption as Record<string, unknown>) ?? {}),
                          enabled: v,
                        },
                      }))
                    }
                    label={t('nodeEditor.vless.encEnable')}
                  />
                  {Boolean((ps.encryption as { enabled?: boolean } | undefined)?.enabled) ? (
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Input
                        label={t('nodeEditor.vless.decryption')}
                        value={String(
                          (ps.encryption as { decryption?: string } | undefined)?.decryption ?? '',
                        )}
                        onChange={(e) =>
                          setPs((prev) => ({
                            ...prev,
                            encryption: {
                              ...((prev.encryption as Record<string, unknown>) ?? {}),
                              enabled: true,
                              decryption: e.target.value,
                            },
                          }))
                        }
                        className="font-mono text-xs"
                      />
                      <Input
                        label={t('nodeEditor.vless.encryption')}
                        value={String(
                          (ps.encryption as { encryption?: string } | undefined)?.encryption ?? '',
                        )}
                        onChange={(e) =>
                          setPs((prev) => ({
                            ...prev,
                            encryption: {
                              ...((prev.encryption as Record<string, unknown>) ?? {}),
                              enabled: true,
                              encryption: e.target.value,
                            },
                          }))
                        }
                        className="font-mono text-xs"
                      />
                    </div>
                  ) : null}
                </CollapsibleCard>
              </>
            ) : null}

            {type === 'trojan' ? (
              <>
                <Select
                  label={t('nodeEditor.securityLayer')}
                  value={String(ps.tls ?? 1)}
                  onChange={(e) => setPs((prev) => ({ ...prev, tls: Number(e.target.value) }))}
                  options={[
                    { value: '1', label: 'TLS' },
                    { value: '2', label: 'Reality' },
                  ]}
                />
                {Number(ps.tls ?? 1) === 1 ? renderTlsBlock('tls_settings', true) : null}
                {Number(ps.tls ?? 1) === 2 ? renderRealityBlock() : null}
                {renderTransportBlock(['tcp', 'ws', 'grpc', 'h2', 'httpupgrade', 'xhttp'])}
              </>
            ) : null}

            {type === 'hysteria' ? (
              <>
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <Select
                    label={t('nodeEditor.hy.version')}
                    value={String((ps as Partial<HysteriaSettings>).version ?? 2)}
                    onChange={(e) =>
                      setPs((prev) => ({ ...prev, version: Number(e.target.value) as 1 | 2 }))
                    }
                    options={[
                      { value: '2', label: 'Hysteria2 (v2)' },
                      { value: '1', label: 'Hysteria v1' },
                    ]}
                  />
                  {Number((ps as Partial<HysteriaSettings>).version ?? 2) === 1 ? (
                    <Select
                      label={t('nodeEditor.hy.alpnV1')}
                      value={String((ps as Partial<HysteriaSettings>).alpn ?? 'hysteria')}
                      onChange={(e) => setPs((prev) => ({ ...prev, alpn: e.target.value }))}
                      options={[
                        { value: 'hysteria', label: 'hysteria' },
                        { value: 'http/1.1', label: 'http/1.1' },
                        { value: 'h2', label: 'h2' },
                        { value: 'h3', label: 'h3' },
                      ]}
                    />
                  ) : null}
                  <Input
                    label={t('nodeEditor.hy.upMbps')}
                    type="number"
                    value={String((ps as Partial<HysteriaSettings>).bandwidth?.up ?? '')}
                    onChange={(e) =>
                      setPs((prev) => ({
                        ...prev,
                        bandwidth: {
                          ...((prev as Partial<HysteriaSettings>).bandwidth ?? {}),
                          up: e.target.value ? Number(e.target.value) : null,
                        },
                      }))
                    }
                  />
                  <Input
                    label={t('nodeEditor.hy.downMbps')}
                    type="number"
                    value={String((ps as Partial<HysteriaSettings>).bandwidth?.down ?? '')}
                    onChange={(e) =>
                      setPs((prev) => ({
                        ...prev,
                        bandwidth: {
                          ...((prev as Partial<HysteriaSettings>).bandwidth ?? {}),
                          down: e.target.value ? Number(e.target.value) : null,
                        },
                      }))
                    }
                  />
                  <Input
                    label={t('nodeEditor.hy.portRange')}
                    value={String((ps as Partial<HysteriaSettings>).port_range ?? '')}
                    onChange={(e) => setPs((prev) => ({ ...prev, port_range: e.target.value }))}
                    placeholder="20000-40000"
                  />
                  <Input
                    label={t('nodeEditor.hy.hopInterval')}
                    type="number"
                    value={String((ps as Partial<HysteriaSettings>).hop_interval ?? '')}
                    onChange={(e) =>
                      setPs((prev) => ({
                        ...prev,
                        hop_interval: e.target.value ? Number(e.target.value) : null,
                      }))
                    }
                    placeholder="30"
                  />
                </div>
                <CollapsibleCard
                  title={t('nodeEditor.hy.obfsEnable')}
                  defaultOpen={Boolean((ps as Partial<HysteriaSettings>).obfs?.open)}
                >
                  <Switch
                    checked={Boolean((ps as Partial<HysteriaSettings>).obfs?.open)}
                    onChange={(v) =>
                      setPs((prev) => ({
                        ...prev,
                        obfs: {
                          ...((prev as Partial<HysteriaSettings>).obfs ?? {
                            type: 'salamander',
                            password: '',
                          }),
                          open: v,
                        },
                      }))
                    }
                    label={t('nodeEditor.hy.obfsEnable')}
                  />
                  {(ps as Partial<HysteriaSettings>).obfs?.open ? (
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Input
                        label={t('nodeEditor.hy.obfsType')}
                        value={String((ps as Partial<HysteriaSettings>).obfs?.type ?? 'salamander')}
                        onChange={(e) =>
                          setPs((prev) => ({
                            ...prev,
                            obfs: {
                              ...((prev as Partial<HysteriaSettings>).obfs ?? { open: true }),
                              type: e.target.value,
                            },
                          }))
                        }
                      />
                      <Input
                        label={t('nodeEditor.hy.obfsPassword')}
                        value={String((ps as Partial<HysteriaSettings>).obfs?.password ?? '')}
                        onChange={(e) =>
                          setPs((prev) => ({
                            ...prev,
                            obfs: {
                              ...((prev as Partial<HysteriaSettings>).obfs ?? { open: true }),
                              password: e.target.value,
                            },
                          }))
                        }
                        rightAddon={
                          <button
                            type="button"
                            onClick={() =>
                              setPs((prev) => ({
                                ...prev,
                                obfs: {
                                  ...((prev as Partial<HysteriaSettings>).obfs ?? {
                                    open: true,
                                    type: 'salamander',
                                  }),
                                  password: generateRandomAlphaNum(16),
                                },
                              }))
                            }
                            className="text-xs font-semibold text-[var(--accent-primary)] cursor-pointer"
                          >
                            {t('common.generate')}
                          </button>
                        }
                      />
                    </div>
                  ) : null}
                </CollapsibleCard>
                {renderTlsBlock('tls', false)}
              </>
            ) : null}

            {type === 'tuic' ? (
              <>
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
                  <Select
                    label={t('nodeEditor.tuic.version')}
                    value={String((ps as Partial<TuicSettings>).version ?? 5)}
                    onChange={(e) =>
                      setPs((prev) => ({ ...prev, version: Number(e.target.value) as 4 | 5 }))
                    }
                    options={[
                      { value: '5', label: 'TUIC v5' },
                      { value: '4', label: 'TUIC v4' },
                    ]}
                  />
                  <Select
                    label={t('nodeEditor.tuic.congestion')}
                    value={String((ps as Partial<TuicSettings>).congestion_control ?? 'bbr')}
                    onChange={(e) =>
                      setPs((prev) => ({ ...prev, congestion_control: e.target.value }))
                    }
                    options={[
                      { value: 'bbr', label: 'BBR' },
                      { value: 'cubic', label: 'CUBIC' },
                      { value: 'new_reno', label: 'New Reno' },
                    ]}
                  />
                  <Select
                    label={t('nodeEditor.tuic.udpRelay')}
                    value={String((ps as Partial<TuicSettings>).udp_relay_mode ?? 'native')}
                    onChange={(e) => setPs((prev) => ({ ...prev, udp_relay_mode: e.target.value }))}
                    options={[
                      { value: 'native', label: t('nodeEditor.tuic.udpNative') },
                      { value: 'quic', label: t('nodeEditor.tuic.udpQuic') },
                    ]}
                  />
                </div>
                <div className="space-y-1.5">
                  <div className="text-sm font-medium text-[var(--ink-primary)]">
                    {t('nodeEditor.tuic.alpn')}
                  </div>
                  <div className="flex flex-wrap gap-2">
                    {['h3', 'h2', 'http/1.1'].map((proto) => {
                      const current = (ps as Partial<TuicSettings>).alpn ?? ['h3'];
                      const active = current.includes(proto);
                      return (
                        <button
                          key={proto}
                          type="button"
                          onClick={() => {
                            const next = active
                              ? current.filter((x) => x !== proto)
                              : [...current, proto];
                            setPs((prev) => ({ ...prev, alpn: next }));
                          }}
                          className={`rounded-lg border px-3 py-1 font-mono text-xs font-medium transition-colors cursor-pointer ${
                            active
                              ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                              : 'border-[var(--border-default)] text-[var(--ink-secondary)]'
                          }`}
                        >
                          {proto}
                        </button>
                      );
                    })}
                  </div>
                </div>
                {renderTlsBlock('tls', false)}
              </>
            ) : null}

            {type === 'anytls' ? (
              <>
                {renderTlsBlock('tls', false)}
                <div className="space-y-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-sm font-medium text-[var(--ink-primary)]">
                      {t('nodeEditor.anytls.paddingTitle')}
                    </span>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() =>
                        setPs((prev) => ({
                          ...prev,
                          padding_scheme: [...DEFAULT_ANYTLS_PADDING],
                        }))
                      }
                    >
                      {t('nodeEditor.anytls.useDefault')}
                    </Button>
                  </div>
                  <Textarea
                    rows={8}
                    value={((ps as AnyTlsSettings).padding_scheme ?? []).join('\n')}
                    onChange={(e) =>
                      setPs((prev) => ({
                        ...prev,
                        padding_scheme: e.target.value
                          .split('\n')
                          .map((l) => l.trim())
                          .filter(Boolean),
                      }))
                    }
                    className="font-mono text-xs"
                  />
                </div>
              </>
            ) : null}

            {type === 'http' || type === 'naive' ? (
              <>
                <Select
                  label={t('nodeEditor.httpNaive.tlsLabel')}
                  value={String(ps.tls ?? 1)}
                  onChange={(e) => setPs((prev) => ({ ...prev, tls: Number(e.target.value) }))}
                  options={[
                    { value: '0', label: t('nodeEditor.httpNaive.tlsDisabled') },
                    { value: '1', label: t('nodeEditor.httpNaive.tlsEnabled') },
                  ]}
                />
                {Number(ps.tls ?? 1) === 1 ? renderTlsBlock('tls_settings', false) : null}
              </>
            ) : null}

            {type === 'mieru' ? (
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Select
                  label={t('nodeEditor.mieru.transport')}
                  value={String((ps as Partial<MieruSettings>).transport ?? 'TCP')}
                  onChange={(e) => setPs((prev) => ({ ...prev, transport: e.target.value }))}
                  options={[
                    { value: 'TCP', label: 'TCP' },
                    { value: 'UDP', label: 'UDP' },
                  ]}
                />
                <Input
                  label={t('nodeEditor.mieru.trafficPattern')}
                  value={String((ps as Partial<MieruSettings>).traffic_pattern ?? '')}
                  onChange={(e) => setPs((prev) => ({ ...prev, traffic_pattern: e.target.value }))}
                  className="font-mono text-xs"
                  rightAddon={
                    <button
                      type="button"
                      onClick={() =>
                        setPs((prev) => ({
                          ...prev,
                          traffic_pattern: btoa(generateRandomAlphaNum(24)),
                        }))
                      }
                      className="text-xs font-semibold text-[var(--accent-primary)] cursor-pointer"
                    >
                      {t('common.generate')}
                    </button>
                  }
                />
              </div>
            ) : null}

            {type === 'socks' ? (
              <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 p-4 text-sm leading-relaxed text-[var(--ink-secondary)]">
                {t('nodeEditor.socks.notice')}
              </div>
            ) : null}
          </div>
        ) : null}

        {/* TAB 3: Advanced (Cert / DNS-01, Multiplex / TCP Brutal, Custom Outbounds & Routes) */}
        {drawerTab === 'advanced' ? (
          <div className="space-y-4">
            {/* Cert Config */}
            <CollapsibleCard
              title={t('nodeEditor.cert.title')}
              badge={
                <Badge variant={certConfig.cert_mode !== 'none' ? 'primary' : 'neutral'} size="sm">
                  {getCertModeLabel(t, certConfig.cert_mode)}
                </Badge>
              }
              defaultOpen
            >
              <Select
                label={t('nodeEditor.cert.mode')}
                value={certConfig.cert_mode}
                onChange={(e) =>
                  setCertConfig((prev) => ({
                    ...prev,
                    cert_mode: e.target.value as CertConfig['cert_mode'],
                  }))
                }
                options={[
                  { value: 'none', label: t('nodeEditor.cert.mode.none') },
                  { value: 'self', label: t('nodeEditor.cert.mode.self') },
                  { value: 'http', label: t('nodeEditor.cert.mode.http') },
                  { value: 'dns', label: t('nodeEditor.cert.mode.dns') },
                  { value: 'content', label: t('nodeEditor.cert.mode.content') },
                  { value: 'file', label: t('nodeEditor.cert.mode.file') },
                ]}
              />

              {certConfig.cert_mode === 'http' || certConfig.cert_mode === 'dns' ? (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Input
                    label={t('nodeEditor.cert.domain')}
                    value={certConfig.domain ?? ''}
                    onChange={(e) => setCertConfig((p) => ({ ...p, domain: e.target.value }))}
                    placeholder="edge.example.com"
                  />
                  <Input
                    label={t('nodeEditor.cert.email')}
                    value={certConfig.email ?? ''}
                    onChange={(e) => setCertConfig((p) => ({ ...p, email: e.target.value }))}
                    placeholder="ops@example.com"
                  />
                  {certConfig.cert_mode === 'http' ? (
                    <Input
                      label={t('nodeEditor.cert.httpPort')}
                      type="number"
                      value={String(certConfig.http_port ?? 80)}
                      onChange={(e) =>
                        setCertConfig((p) => ({ ...p, http_port: Number(e.target.value) || 80 }))
                      }
                    />
                  ) : (
                    <>
                      <Input
                        label={t('nodeEditor.cert.dnsProvider')}
                        value={certConfig.dns_provider ?? ''}
                        onChange={(e) =>
                          setCertConfig((p) => ({ ...p, dns_provider: e.target.value }))
                        }
                        placeholder="cloudflare, alidns, route53..."
                      />
                      <Textarea
                        label={t('nodeEditor.cert.dnsEnv')}
                        rows={4}
                        value={dnsEnvText}
                        onChange={(e) => setDnsEnvText(e.target.value)}
                        placeholder="CLOUDFLARE_DNS_API_TOKEN=..."
                        className="font-mono text-xs"
                        containerClassName="sm:col-span-2"
                      />
                    </>
                  )}
                </div>
              ) : null}

              {certConfig.cert_mode === 'content' || certConfig.cert_mode === 'file' ? (
                <div className="grid grid-cols-1 gap-3">
                  <Textarea
                    label={
                      certConfig.cert_mode === 'file'
                        ? t('nodeEditor.cert.certPath')
                        : t('nodeEditor.cert.certPem')
                    }
                    rows={certConfig.cert_mode === 'file' ? 2 : 4}
                    value={certConfig.cert_content ?? ''}
                    onChange={(e) => setCertConfig((p) => ({ ...p, cert_content: e.target.value }))}
                    className="font-mono text-xs"
                  />
                  <Textarea
                    label={
                      certConfig.cert_mode === 'file'
                        ? t('nodeEditor.cert.keyPath')
                        : t('nodeEditor.cert.keyPem')
                    }
                    rows={certConfig.cert_mode === 'file' ? 2 : 4}
                    value={certConfig.key_content ?? ''}
                    onChange={(e) => setCertConfig((p) => ({ ...p, key_content: e.target.value }))}
                    className="font-mono text-xs"
                  />
                </div>
              ) : null}
            </CollapsibleCard>

            {/* Multiplex & TCP Brutal */}
            {type === 'vmess' || type === 'vless' || type === 'trojan' ? (
              <CollapsibleCard
                title={t('nodeEditor.mux.title')}
                badge={
                  multiplex.enabled ? (
                    <Badge variant="primary" size="sm">
                      {multiplex.protocol ?? 'smux'}
                    </Badge>
                  ) : null
                }
                defaultOpen={multiplex.enabled}
              >
                <Switch
                  checked={multiplex.enabled}
                  onChange={(v) => setMultiplex((prev) => ({ ...prev, enabled: v }))}
                  label={t('nodeEditor.mux.title')}
                  description={t('nodeEditor.mux.desc')}
                />
                {multiplex.enabled ? (
                  <>
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Select
                        label={t('nodeEditor.mux.protocol')}
                        value={multiplex.protocol ?? 'smux'}
                        onChange={(e) =>
                          setMultiplex((prev) => ({
                            ...prev,
                            protocol: e.target.value as MultiplexSettings['protocol'],
                          }))
                        }
                        options={[
                          { value: 'smux', label: 'smux' },
                          { value: 'yamux', label: 'yamux' },
                          { value: 'h2mux', label: 'h2mux' },
                        ]}
                      />
                      <Input
                        label={t('nodeEditor.mux.maxConns')}
                        type="number"
                        min={1}
                        value={String(multiplex.max_connections ?? 4)}
                        onChange={(e) =>
                          setMultiplex((prev) => ({
                            ...prev,
                            max_connections: Number(e.target.value) || 4,
                          }))
                        }
                      />
                    </div>
                    <Switch
                      checked={Boolean(multiplex.padding)}
                      onChange={(v) => setMultiplex((prev) => ({ ...prev, padding: v }))}
                      label={t('nodeEditor.mux.padding')}
                    />
                    <div className="space-y-3 border-t border-[var(--border-default)] pt-3">
                      <Switch
                        checked={Boolean(multiplex.brutal?.enabled)}
                        onChange={(v) =>
                          setMultiplex((prev) => ({
                            ...prev,
                            brutal: {
                              up_mbps: prev.brutal?.up_mbps ?? 100,
                              down_mbps: prev.brutal?.down_mbps ?? 100,
                              enabled: v,
                            },
                          }))
                        }
                        label={t('nodeEditor.mux.brutal')}
                      />
                      {multiplex.brutal?.enabled ? (
                        <div className="grid grid-cols-2 gap-3">
                          <Input
                            label={t('nodeEditor.mux.upMbps')}
                            type="number"
                            value={String(multiplex.brutal.up_mbps)}
                            onChange={(e) =>
                              setMultiplex((prev) => ({
                                ...prev,
                                brutal: {
                                  ...(prev.brutal ?? {
                                    enabled: true,
                                    up_mbps: 100,
                                    down_mbps: 100,
                                  }),
                                  up_mbps: Number(e.target.value) || 100,
                                },
                              }))
                            }
                          />
                          <Input
                            label={t('nodeEditor.mux.downMbps')}
                            type="number"
                            value={String(multiplex.brutal.down_mbps)}
                            onChange={(e) =>
                              setMultiplex((prev) => ({
                                ...prev,
                                brutal: {
                                  ...(prev.brutal ?? {
                                    enabled: true,
                                    up_mbps: 100,
                                    down_mbps: 100,
                                  }),
                                  down_mbps: Number(e.target.value) || 100,
                                },
                              }))
                            }
                          />
                        </div>
                      ) : null}
                    </div>
                  </>
                ) : null}
              </CollapsibleCard>
            ) : null}

            {/* Custom Outbounds & Routes */}
            <CollapsibleCard
              title={`${t('nodeEditor.customOutbounds')} / ${t('nodeEditor.customRoutes')}`}
              defaultOpen={
                customOutboundsText.trim() !== '[]' || customRoutesText.trim() !== '[]'
              }
            >
              <Textarea
                label={t('nodeEditor.customOutbounds')}
                hint={t('nodeEditor.customJsonHint')}
                error={errors.customOutbounds}
                rows={5}
                value={customOutboundsText}
                onChange={(e) => {
                  setCustomOutboundsText(e.target.value);
                  clearError('customOutbounds');
                }}
                className="font-mono text-xs"
              />
              <Textarea
                label={t('nodeEditor.customRoutes')}
                hint={t('nodeEditor.customJsonHint')}
                error={errors.customRoutes}
                rows={5}
                value={customRoutesText}
                onChange={(e) => {
                  setCustomRoutesText(e.target.value);
                  clearError('customRoutes');
                }}
                className="font-mono text-xs"
              />
            </CollapsibleCard>
          </div>
        ) : null}
      </div>
    </Drawer>
  );
}
