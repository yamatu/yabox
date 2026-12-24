import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Edit3, Layers, Plus, Route as RouteIcon, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import {
  createGroup,
  createRoute,
  deleteGroup,
  deleteRoute,
  getGroups,
  getRoutes,
  updateGroup,
  updateRoute,
} from '@/api/console';
import {
  Badge,
  Button,
  ConfirmDialog,
  DataTable,
  Input,
  Modal,
  Select,
  Tabs,
  Textarea,
  formatDateTime,
  type DataTableColumn,
} from '@/components/ui';
import type { PermissionGroupDTO, RouteAction, RouteRuleDTO } from '@/types/console';
import { ConsolePageHeader, showErrorToast } from './shared';
import { getRouteActionBadgeLabel, useInfraT } from './consoleI18nInfra';

export function GroupsRoutesPage() {
  const { t, locale } = useInfraT();
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<'groups' | 'routes'>('groups');

  // Groups modal
  const [groupModalOpen, setGroupModalOpen] = useState(false);
  const [editingGroup, setEditingGroup] = useState<PermissionGroupDTO | null>(null);
  const [groupName, setGroupName] = useState('');
  const [deleteGroupTarget, setDeleteGroupTarget] = useState<PermissionGroupDTO | null>(null);

  // Routes modal
  const [routeModalOpen, setRouteModalOpen] = useState(false);
  const [editingRoute, setEditingRoute] = useState<RouteRuleDTO | null>(null);
  const [routeRemarks, setRouteRemarks] = useState('');
  const [routeMatchText, setRouteMatchText] = useState('');
  const [routeAction, setRouteAction] = useState<RouteAction>('block');
  const [routeActionVal, setRouteActionVal] = useState('');
  const [deleteRouteTarget, setDeleteRouteTarget] = useState<RouteRuleDTO | null>(null);

  const groupsQuery = useQuery({ queryKey: ['console', 'groups'], queryFn: getGroups });
  const routesQuery = useQuery({ queryKey: ['console', 'routes'], queryFn: getRoutes });

  const saveGroupMut = useMutation({
    mutationFn: () =>
      editingGroup ? updateGroup(editingGroup.id, groupName.trim()) : createGroup(groupName.trim()),
    onSuccess: () => {
      toast.success(
        editingGroup
          ? t('groupsRoutes.group.savedUpdate')
          : t('groupsRoutes.group.savedCreate'),
      );
      setGroupModalOpen(false);
      setEditingGroup(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'groups'] });
    },
    onError: (e) => showErrorToast(e, t('groupsRoutes.group.saveFail')),
  });

  const deleteGroupMut = useMutation({
    mutationFn: deleteGroup,
    onSuccess: () => {
      toast.success(t('groupsRoutes.group.deleted'));
      setDeleteGroupTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'groups'] });
    },
    onError: (e) => showErrorToast(e, t('groupsRoutes.group.deleteFail')),
  });

  const saveRouteMut = useMutation({
    mutationFn: () => {
      const match = routeMatchText
        .split('\n')
        .map((l) => l.trim())
        .filter(Boolean);
      const payload = {
        remarks: routeRemarks.trim(),
        match,
        action: routeAction,
        action_value:
          routeAction === 'dns' || routeAction === 'proxy' ? routeActionVal.trim() || null : null,
      };
      return editingRoute ? updateRoute(editingRoute.id, payload) : createRoute(payload);
    },
    onSuccess: () => {
      toast.success(
        editingRoute
          ? t('groupsRoutes.route.savedUpdate')
          : t('groupsRoutes.route.savedCreate'),
      );
      setRouteModalOpen(false);
      setEditingRoute(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'routes'] });
    },
    onError: (e) => showErrorToast(e, t('groupsRoutes.route.saveFail')),
  });

  const deleteRouteMut = useMutation({
    mutationFn: deleteRoute,
    onSuccess: () => {
      toast.success(t('groupsRoutes.route.deleted'));
      setDeleteRouteTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'routes'] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const groupColumns: DataTableColumn<PermissionGroupDTO>[] = [
    {
      key: 'id',
      header: t('groupsRoutes.group.colId'),
      sortable: true,
      render: (g) => <span className="font-mono text-xs font-semibold tabular-nums">#{g.id}</span>,
    },
    {
      key: 'name',
      header: t('groupsRoutes.group.colName'),
      sortable: true,
      render: (g) => <span className="font-medium text-[var(--ink-primary)]">{g.name}</span>,
    },
    {
      key: 'users_count',
      header: t('groupsRoutes.group.colUsers'),
      sortable: true,
      render: (g) => (
        <Badge variant="primary" className="tabular-nums">
          {g.users_count}
        </Badge>
      ),
    },
    {
      key: 'nodes_count',
      header: t('groupsRoutes.group.colNodes'),
      sortable: true,
      render: (g) => (
        <Badge variant="info" className="tabular-nums">
          {g.nodes_count}
        </Badge>
      ),
    },
    {
      key: 'updated_at',
      header: t('groupsRoutes.group.colUpdated'),
      render: (g) => (
        <span className="text-xs tabular-nums text-[var(--ink-muted)]">
          {formatDateTime(g.updated_at, locale)}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (g) => (
        <div className="flex items-center justify-end gap-0.5">
          <Button
            size="icon"
            variant="ghost"
            title={t('common.edit')}
            onClick={() => {
              setEditingGroup(g);
              setGroupName(g.name);
              setGroupModalOpen(true);
            }}
            className="h-8 w-8"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('common.delete')}
            onClick={() => setDeleteGroupTarget(g)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const routeColumns: DataTableColumn<RouteRuleDTO>[] = [
    {
      key: 'id',
      header: t('groupsRoutes.route.colId'),
      sortable: true,
      render: (r) => <span className="font-mono text-xs font-semibold tabular-nums">#{r.id}</span>,
    },
    {
      key: 'remarks',
      header: t('groupsRoutes.route.colRemarks'),
      sortable: true,
      render: (r) => <span className="font-medium text-[var(--ink-primary)]">{r.remarks}</span>,
    },
    {
      key: 'match',
      header: t('groupsRoutes.route.colMatch'),
      render: (r) => (
        <div className="space-y-1">
          <Badge variant="neutral" size="sm" className="tabular-nums">
            {t('groupsRoutes.route.patternCount', { count: r.match.length })}
          </Badge>
          <div className="max-w-xs truncate font-mono text-[11px] text-[var(--ink-muted)]">
            {r.match.slice(0, 3).join(', ')}
          </div>
        </div>
      ),
    },
    {
      key: 'action',
      header: t('groupsRoutes.route.colAction'),
      render: (r) => (
        <div className="flex items-center gap-2">
          <Badge
            variant={
              r.action === 'block'
                ? 'danger'
                : r.action === 'dns'
                  ? 'info'
                  : r.action === 'proxy'
                    ? 'primary'
                    : 'success'
            }
          >
            {getRouteActionBadgeLabel(t, r.action)}
          </Badge>
          {r.action_value ? (
            <span className="font-mono text-xs text-[var(--ink-secondary)]">{r.action_value}</span>
          ) : null}
        </div>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (r) => (
        <div className="flex items-center justify-end gap-0.5">
          <Button
            size="icon"
            variant="ghost"
            title={t('common.edit')}
            onClick={() => {
              setEditingRoute(r);
              setRouteRemarks(r.remarks);
              setRouteMatchText((r.match ?? []).join('\n'));
              setRouteAction(r.action);
              setRouteActionVal(r.action_value ?? '');
              setRouteModalOpen(true);
            }}
            className="h-8 w-8"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('common.delete')}
            onClick={() => setDeleteRouteTarget(r)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('groupsRoutes.title')}
        description={t('groupsRoutes.description')}
        actions={
          tab === 'groups' ? (
            <Button
              size="sm"
              onClick={() => {
                setEditingGroup(null);
                setGroupName('');
                setGroupModalOpen(true);
              }}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('groupsRoutes.addGroup')}
            </Button>
          ) : (
            <Button
              size="sm"
              onClick={() => {
                setEditingRoute(null);
                setRouteRemarks('');
                setRouteMatchText('');
                setRouteAction('block');
                setRouteActionVal('');
                setRouteModalOpen(true);
              }}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('groupsRoutes.addRoute')}
            </Button>
          )
        }
      />

      <Tabs
        value={tab}
        onChange={setTab}
        variant="underline"
        items={[
          {
            key: 'groups',
            label: t('groupsRoutes.tab.groups'),
            icon: <Layers className="h-4 w-4" />,
            badge: groupsQuery.data?.length,
          },
          {
            key: 'routes',
            label: t('groupsRoutes.tab.routes'),
            icon: <RouteIcon className="h-4 w-4" />,
            badge: routesQuery.data?.length,
          },
        ]}
      />

      {tab === 'groups' ? (
        <DataTable
          data={groupsQuery.data ?? []}
          columns={groupColumns}
          rowKey={(g) => g.id}
          loading={groupsQuery.isLoading}
          searchable
          searchPlaceholder={t('groupsRoutes.group.searchPlaceholder')}
          emptyTitle={t('groupsRoutes.group.empty')}
        />
      ) : (
        <DataTable
          data={routesQuery.data ?? []}
          columns={routeColumns}
          rowKey={(r) => r.id}
          loading={routesQuery.isLoading}
          searchable
          searchPlaceholder={t('groupsRoutes.route.searchPlaceholder')}
          emptyTitle={t('groupsRoutes.route.empty')}
        />
      )}

      {/* Group Modal */}
      <Modal
        open={groupModalOpen}
        onClose={() => setGroupModalOpen(false)}
        title={
          editingGroup
            ? t('groupsRoutes.group.editTitle', { id: editingGroup.id })
            : t('groupsRoutes.group.createTitle')
        }
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setGroupModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={saveGroupMut.isPending}
              onClick={() => {
                if (groupName.trim().length < 2) {
                  toast.error(t('groupsRoutes.group.nameMinErr'));
                  return;
                }
                saveGroupMut.mutate();
              }}
            >
              {t('common.save')}
            </Button>
          </>
        }
      >
        <Input
          label={t('groupsRoutes.group.nameLabel')}
          required
          value={groupName}
          onChange={(e) => setGroupName(e.target.value)}
          placeholder={t('groupsRoutes.group.namePlaceholder')}
        />
      </Modal>

      {/* Route Modal */}
      <Modal
        open={routeModalOpen}
        onClose={() => setRouteModalOpen(false)}
        title={
          editingRoute
            ? t('groupsRoutes.route.editTitle', { id: editingRoute.id })
            : t('groupsRoutes.route.createTitle')
        }
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setRouteModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={saveRouteMut.isPending}
              onClick={() => {
                if (!routeRemarks.trim() || !routeMatchText.trim()) {
                  toast.error(t('groupsRoutes.route.requiredErr'));
                  return;
                }
                saveRouteMut.mutate();
              }}
            >
              {t('groupsRoutes.route.saveBtn')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Input
            label={t('groupsRoutes.route.remarksLabel')}
            required
            value={routeRemarks}
            onChange={(e) => setRouteRemarks(e.target.value)}
            placeholder={t('groupsRoutes.route.remarksPlaceholder')}
          />
          <Textarea
            label={t('groupsRoutes.route.matchLabel')}
            required
            rows={6}
            value={routeMatchText}
            onChange={(e) => setRouteMatchText(e.target.value)}
            placeholder={'example.com\n*.example.com\n10.0.0.0/8'}
            className="font-mono text-xs"
          />
          <Select
            label={t('groupsRoutes.route.actionLabel')}
            value={routeAction}
            onChange={(e) => setRouteAction(e.target.value as RouteAction)}
            options={[
              { value: 'block', label: t('groupsRoutes.route.action.block') },
              { value: 'direct', label: t('groupsRoutes.route.action.direct') },
              { value: 'dns', label: t('groupsRoutes.route.action.dns') },
              { value: 'proxy', label: t('groupsRoutes.route.action.proxy') },
            ]}
          />
          {routeAction === 'dns' || routeAction === 'proxy' ? (
            <Input
              label={
                routeAction === 'dns'
                  ? t('groupsRoutes.route.dnsValLabel')
                  : t('groupsRoutes.route.proxyValLabel')
              }
              value={routeActionVal}
              onChange={(e) => setRouteActionVal(e.target.value)}
              placeholder={routeAction === 'dns' ? '1.1.1.1' : 'warp-out'}
            />
          ) : null}
        </div>
      </Modal>

      <ConfirmDialog
        open={Boolean(deleteGroupTarget)}
        onClose={() => setDeleteGroupTarget(null)}
        onConfirm={() => {
          if (deleteGroupTarget) deleteGroupMut.mutate(deleteGroupTarget.id);
        }}
        title={t('groupsRoutes.group.deleteTitle')}
        description={t('groupsRoutes.group.deleteDesc', {
          name: deleteGroupTarget?.name ?? '',
        })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteGroupMut.isPending}
      />

      <ConfirmDialog
        open={Boolean(deleteRouteTarget)}
        onClose={() => setDeleteRouteTarget(null)}
        onConfirm={() => {
          if (deleteRouteTarget) deleteRouteMut.mutate(deleteRouteTarget.id);
        }}
        title={t('groupsRoutes.route.deleteTitle')}
        description={t('groupsRoutes.route.deleteDesc', {
          name: deleteRouteTarget?.remarks ?? '',
        })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteRouteMut.isPending}
      />
    </div>
  );
}
