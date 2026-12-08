import { lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useSearchParams } from 'react-router';
import { useTranslation } from 'react-i18next';
import {
  Badge,
  Button,
  Card,
  Checkbox,
  Col,
  ConfigProvider,
  Dropdown,
  Input,
  Layout,
  Modal,
  Pagination,
  Result,
  Row,
  Select,
  Spin,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import type { ColumnsType, TableProps } from 'antd/es/table';
import {
  CalendarOutlined,
  CloseOutlined,
  DeleteOutlined,
  DisconnectOutlined,
  DownloadOutlined,
  EditOutlined,
  FilterOutlined,
  GlobalOutlined,
  InfoCircleOutlined,
  LinkOutlined,
  MoreOutlined,
  PlusCircleOutlined,
  PlusOutlined,
  QrcodeOutlined,
  ReloadOutlined,
  RestOutlined,
  RetweetOutlined,
  SearchOutlined,
  SortAscendingOutlined,
  TeamOutlined,
  UploadOutlined,
  UsergroupAddOutlined,
} from '@ant-design/icons';
import { activateOnKey } from '@/utils/a11y';

import { useTheme } from '@/hooks/useTheme';
import { formatInboundLabel } from '@/lib/inbounds/label';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { useWebSocket } from '@/hooks/useWebSocket';
import { useClients } from '@/hooks/useClients';
import { useNodesQuery } from '@/api/queries/useNodesQuery';
import { useHostsQuery } from '@/api/queries/useHostsQuery';
import { useDatepicker } from '@/hooks/useDatepicker';
import type {
  ClientRecord,
  InboundOption,
  ExternalLink,
  ExternalLinkInput,
} from '@/hooks/useClients';
import ClientTrafficCell from '@/components/clients/ClientTrafficCell';
import ClientSpeedTag, { isActiveSpeed } from '@/components/clients/ClientSpeedTag';
import ClientCardComment from '@/components/clients/ClientCardComment';
import AppSidebar from '@/layouts/AppSidebar';
import { IntlUtil, SizeFormatter } from '@/utils';
import { setMessageInstance } from '@/utils/messageBus';
import { LazyMount } from '@/components/utility';
import {
  SPEED_COLUMN_WIDTH,
  SPEED_TAG_CLASS_NAME,
  SPEED_TAG_STYLE,
} from '@/components/utility/speedTagStyle';
const ClientFormModal = lazy(() => import('./ClientFormModal'));
const ClientInfoModal = lazy(() => import('./ClientInfoModal'));
const ClientQrModal = lazy(() => import('./ClientQrModal'));
const ClientBulkAddModal = lazy(() => import('./ClientBulkAddModal'));
const ClientBulkAdjustModal = lazy(() => import('./ClientBulkAdjustModal'));
const FilterDrawer = lazy(() => import('./FilterDrawer'));
const SubLinksModal = lazy(() => import('./SubLinksModal'));
const BulkAttachInboundsModal = lazy(() => import('./BulkAttachInboundsModal'));
const ClientIpsDialog = lazy(() => import('./ClientIpsDialog'));
const BulkDetachInboundsModal = lazy(() => import('./BulkDetachInboundsModal'));
const TextModal = lazy(() => import('@/components/feedback/TextModal'));
const PromptModal = lazy(() => import('@/components/feedback/PromptModal'));
import { ClientInboundChips, ClientRowActions, ClientServiceCell } from './RowCells';
import OverviewBand from '@/components/rebecca/OverviewBand';
import { useGroupCatalog } from '@/hooks/useGroupCatalog';
import ClientColumnPicker from './ClientColumnPicker';
import { clientColumnOptions, hideClientColumns, useHiddenClientColumns } from './columnVisibility';
import { emptyFilters, activeFilterCount } from './filters';
import type { ClientFilters } from './filters';
import './ClientsPage.css';

const FILTER_STATE_KEY = 'clientsFilterState';
const DISABLED_PAGE_SIZE = 200;
const DEFAULT_TABLE_PAGE_SIZE = 25;

// The server sends exact counters but caps the email arrays behind them, so a
// panel with thousands of depleted clients neither ships nor renders them all.
// The trailing chip reports what the popover left out.
function ClientEmailList({ emails, total }: { emails: string[]; total: number }) {
  const hidden = total - emails.length;
  return (
    <div className="client-email-list">
      {emails.map((e) => (
        <div key={e}>{e}</div>
      ))}
      {hidden > 0 && <div className="client-email-more">+{hidden}</div>}
    </div>
  );
}

type Bucket = 'active' | 'deactive' | 'depleted' | 'expiring';

interface PersistedFilterState {
  searchKey: string;
  filters: ClientFilters;
  sort: string;
  matchCase: boolean;
  matchWhole: boolean;
  // The page size resolved on the previous visit. Without it the first list
  // request has to wait for /setting/defaultSettings just to learn how many rows
  // to ask for, which serialises two round trips on every load.
  pageSize: number | null;
}

const INBOUND_PROTOCOL_COLORS: Record<string, string> = {
  vless: 'blue',
  vmess: 'geekblue',
  trojan: 'volcano',
  shadowsocks: 'magenta',
  hysteria: 'cyan',
  hysteria2: 'green',
  wireguard: 'gold',
  amneziawg: 'yellow',
  http: 'purple',
  mixed: 'lime',
  tunnel: 'orange',
  tuic: 'orange',
};
const INBOUND_CHIP_LIMIT = 1;
// A shared empty array keeps the memoised chip cell from seeing a fresh prop for
// every unattached client on every render.
const EMPTY_INBOUND_IDS: number[] = [];
const EMPTY_GROUP_IDS: number[] = [];

function readFilterState(): PersistedFilterState {
  try {
    const raw = JSON.parse(localStorage.getItem(FILTER_STATE_KEY) || '{}');
    const fromRaw = (raw.filters ?? {}) as Partial<ClientFilters>;
    return {
      searchKey: typeof raw.searchKey === 'string' ? raw.searchKey : '',
      filters: {
        ...emptyFilters(),
        ...fromRaw,
        buckets: Array.isArray(fromRaw.buckets) ? fromRaw.buckets : [],
        protocols: Array.isArray(fromRaw.protocols) ? fromRaw.protocols : [],
        inboundIds: Array.isArray(fromRaw.inboundIds) ? fromRaw.inboundIds : [],
        nodeIds: Array.isArray(fromRaw.nodeIds) ? fromRaw.nodeIds : [],
        groups: Array.isArray(fromRaw.groups) ? fromRaw.groups : [],
      },
      sort: typeof raw.sort === 'string' ? raw.sort : '',
      pageSize: typeof raw.pageSize === 'number' && raw.pageSize > 0 ? raw.pageSize : null,
      matchCase: raw.matchCase === true,
      matchWhole: raw.matchWhole === true,
    };
  } catch {
    return {
      searchKey: '',
      filters: emptyFilters(),
      sort: '',
      pageSize: null,
      matchCase: false,
      matchWhole: false,
    };
  }
}

function gbToBytes(gb: number | undefined): number {
  if (!gb || gb <= 0) return 0;
  return Math.round(gb * 1024 * 1024 * 1024);
}

const SORT_OPTIONS: {
  value: string;
  column: string;
  order: 'ascend' | 'descend';
  labelKey: string;
}[] = [
  {
    value: 'createdAt:ascend',
    column: 'createdAt',
    order: 'ascend',
    labelKey: 'pages.clients.sortOldest',
  },
  {
    value: 'createdAt:descend',
    column: 'createdAt',
    order: 'descend',
    labelKey: 'pages.clients.sortNewest',
  },
  {
    value: 'updatedAt:descend',
    column: 'updatedAt',
    order: 'descend',
    labelKey: 'pages.clients.sortRecentlyUpdated',
  },
  {
    value: 'lastOnline:descend',
    column: 'lastOnline',
    order: 'descend',
    labelKey: 'pages.clients.sortRecentlyOnline',
  },
  {
    value: 'email:ascend',
    column: 'email',
    order: 'ascend',
    labelKey: 'pages.clients.sortEmailAZ',
  },
  {
    value: 'email:descend',
    column: 'email',
    order: 'descend',
    labelKey: 'pages.clients.sortEmailZA',
  },
  {
    value: 'traffic:descend',
    column: 'traffic',
    order: 'descend',
    labelKey: 'pages.clients.sortMostTraffic',
  },
  {
    value: 'remaining:descend',
    column: 'remaining',
    order: 'descend',
    labelKey: 'pages.clients.sortHighestRemaining',
  },
  {
    value: 'expiryTime:ascend',
    column: 'expiryTime',
    order: 'ascend',
    labelKey: 'pages.clients.sortExpiringSoonest',
  },
];

const DEFAULT_SORT = SORT_OPTIONS[0];

function sortValueFor(column: string | null, order: 'ascend' | 'descend' | null): string {
  if (!column || !order) return DEFAULT_SORT.value;
  return `${column}:${order}`;
}

export default function ClientsPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { datepicker } = useDatepicker();
  const { isMobile } = useMediaQuery();
  const [modal, modalContextHolder] = Modal.useModal();
  const [messageApi, messageContextHolder] = message.useMessage();
  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);

  const {
    clients,
    total,
    filtered,
    summary,
    allGroups,
    setQuery,
    inbounds,
    onlines,
    transitioning,
    fetched,
    fetchError,
    subSettings,
    tgBotEnable,
    expireDiff,
    trafficDiff,
    pageSize,
    settingsReady,
    create,
    update,
    remove,
    bulkDelete,
    bulkAdjust,
    bulkEnable,
    bulkDisable,
    bulkRemoveFromGroup,
    setGroups,
    setExternalLinks,
    bulkAttach,
    bulkDetach,
    resetTraffic,
    revokeSub,
    resetAllTraffics,
    delDepleted,
    delOrphans,
    exportClients,
    importClients,
    setEnable,
    clientSpeed,
    applyTrafficEvent,
    applyClientStatsEvent,
    refresh,
    hydrate,
  } = useClients();

  useWebSocket({
    traffic: applyTrafficEvent,
    client_stats: applyClientStatsEvent,
  });

  // Node list for the Nodes filter; the section only renders when the panel
  // actually manages nodes (#4997).
  const { nodes } = useNodesQuery();
  // Tunnel configs advertise these Hosts, so an empty list must mean "no hosts"
  // and not "not loaded yet" — the page gate waits for it.
  const {
    hosts,
    fetched: hostsFetched,
    fetchError: hostsFetchError,
    refetch: refetchHosts,
  } = useHostsQuery();
  const hostsError = hosts.length > 0 ? '' : hostsFetchError;

  const [togglingEmail, setTogglingEmail] = useState<string | null>(null);
  const [showResellerClients, setShowResellerClients] = useState(false);
  const [formOpen, setFormOpen] = useState(false);
  const [formMode, setFormMode] = useState<'add' | 'edit'>('add');
  const [editingClient, setEditingClient] = useState<ClientRecord | null>(null);
  const [editingAttachedIds, setEditingAttachedIds] = useState<number[]>([]);
  const [editingGroupIds, setEditingGroupIds] = useState<number[]>([]);
  const [editingExternalLinks, setEditingExternalLinks] = useState<ExternalLink[]>([]);
  const [editingTunnelAllowedIPs, setEditingTunnelAllowedIPs] = useState<Record<number, string>>(
    {},
  );
  // Phase 4: undefined until a hydrate actually loaded the quota, so
  // the edit form never sends (and can never wipe) an unknown value.
  const [editingEmergencyQuota, setEditingEmergencyQuota] = useState<number | undefined>(undefined);
  const [infoOpen, setInfoOpen] = useState(false);
  const [infoClient, setInfoClient] = useState<ClientRecord | null>(null);
  const [qrOpen, setQrOpen] = useState(false);
  const [qrClient, setQrClient] = useState<ClientRecord | null>(null);
  const [viewingTunnelAllowedIPs, setViewingTunnelAllowedIPs] = useState<Record<number, string>>(
    {},
  );
  const [bulkAddOpen, setBulkAddOpen] = useState(false);
  const [bulkAdjustOpen, setBulkAdjustOpen] = useState(false);
  const [subLinksOpen, setSubLinksOpen] = useState(false);
  // Emails the SubLinks modal is scoped to when opened from a row action;
  // null = the current selection (bulk-bar entry point).
  const [subLinksScope, setSubLinksScope] = useState<string[] | null>(null);
  const openSubLinks = useCallback((emails: string[]) => {
    setSubLinksScope(emails);
    setSubLinksOpen(true);
  }, []);
  // Inbound-group catalog for the Service column (group id → name).
  const groupCatalog = useGroupCatalog(true);
  const groupNamesById = useMemo(() => {
    const map = new Map<number, string>();
    for (const g of groupCatalog ?? []) map.set(g.id, g.name);
    return map;
  }, [groupCatalog]);
  const [bulkAttachOpen, setBulkAttachOpen] = useState(false);
  // Rebecca "Get IPs" dialog (row action), scoped to one client email.
  const [ipsEmail, setIpsEmail] = useState<string | null>(null);
  const [bulkDetachOpen, setBulkDetachOpen] = useState(false);
  const [selectedRowKeys, setSelectedRowKeys] = useState<string[]>([]);

  const [textOpen, setTextOpen] = useState(false);
  const [textTitle, setTextTitle] = useState('');
  const [textContent, setTextContent] = useState('');
  const [textFileName, setTextFileName] = useState('');
  const [promptOpen, setPromptOpen] = useState(false);
  const [promptTitle, setPromptTitle] = useState('');
  const [promptOkText, setPromptOkText] = useState('');
  const [promptInitial, setPromptInitial] = useState('');
  const [promptLoading, setPromptLoading] = useState(false);
  const [promptHandler, setPromptHandler] = useState<
    ((value: string) => Promise<boolean | void> | boolean | void) | null
  >(null);

  const initial = readFilterState();
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const searchParam = searchParams.get('search');
  const [searchKey, setSearchKey] = useState(
    searchParam !== null ? searchParam : initial.searchKey,
  );
  const [filters, setFilters] = useState<ClientFilters>(initial.filters);
  const [filterDrawerOpen, setFilterDrawerOpen] = useState(false);
  // Rebecca search toggles (services-page pattern): Aa = match case,
  // W = whole word. They ride the paged query to the server.
  const [matchCase, setMatchCase] = useState(initial.matchCase);
  const [matchWhole, setMatchWhole] = useState(initial.matchWhole);

  const initialSort = SORT_OPTIONS.find((o) => o.value === initial.sort) ?? DEFAULT_SORT;
  const [sortColumn, setSortColumn] = useState<string | null>(initialSort.column);
  const [sortOrder, setSortOrder] = useState<'ascend' | 'descend' | null>(initialSort.order);
  const [currentPage, setCurrentPage] = useState(1);
  // Derived, not mirrored into state by an effect: an effect lags one render
  // behind the settings arriving, and that lag is what made the page fetch the
  // list once with the placeholder size and again with the real one.
  const [pageSizeChoice, setPageSizeChoice] = useState<number | null>(null);
  const settingsPageSize = settingsReady ? (pageSize > 0 ? pageSize : DISABLED_PAGE_SIZE) : null;
  // Last visit's resolved size stands in until the settings land, so the list
  // request goes out with the page mount instead of queueing behind them. If the
  // admin has since changed the setting the authoritative value replaces it and
  // costs one refetch — only on the load that follows the change. Null means
  // nothing is known yet, which is the one case worth waiting for.
  const resolvedPageSize = pageSizeChoice ?? settingsPageSize ?? initial.pageSize;
  const tablePageSize = resolvedPageSize ?? DEFAULT_TABLE_PAGE_SIZE;
  // debouncedSearch lags behind the input so we don't spam the server on every
  // keystroke; the search box still feels instant locally.
  const [debouncedSearch, setDebouncedSearch] = useState(searchKey);
  const [prevLocationKey, setPrevLocationKey] = useState(location.key);

  if (location.key !== prevLocationKey) {
    setPrevLocationKey(location.key);
    if (searchParam !== null) {
      setSearchKey(searchParam);
      setDebouncedSearch(searchParam);
    }
  }

  useEffect(() => {
    localStorage.setItem(
      FILTER_STATE_KEY,
      JSON.stringify({
        searchKey,
        filters,
        sort: sortValueFor(sortColumn, sortOrder),
        // Only ever persist a size we actually resolved, never the render fallback.
        pageSize: resolvedPageSize,
        matchCase,
        matchWhole,
      }),
    );
  }, [searchKey, filters, sortColumn, sortOrder, resolvedPageSize, matchCase, matchWhole]);

  useEffect(() => {
    const handle = window.setTimeout(() => setDebouncedSearch(searchKey), 300);
    return () => window.clearTimeout(handle);
  }, [searchKey]);

  // A filter or sort change returns to page 1 — otherwise an empty result set
  // on a high page number leaves the user staring at "no clients".
  const [pagedFor, setPagedFor] = useState({
    debouncedSearch,
    filters,
    sortColumn,
    sortOrder,
    matchCase,
    matchWhole,
  });
  if (
    pagedFor.debouncedSearch !== debouncedSearch ||
    pagedFor.filters !== filters ||
    pagedFor.sortColumn !== sortColumn ||
    pagedFor.sortOrder !== sortOrder ||
    pagedFor.matchCase !== matchCase ||
    pagedFor.matchWhole !== matchWhole
  ) {
    setPagedFor({ debouncedSearch, filters, sortColumn, sortOrder, matchCase, matchWhole });
    setCurrentPage(1);
  }

  // The node filter maps onto inbound ids client-side (#4997): the paging API
  // already accepts an inbound CSV, so nodes never have to reach the backend.
  // Sentinel 0 = "local panel" (inbounds without a nodeId).
  const effectiveInboundCsv = useMemo(() => {
    if (!filters.nodeIds.length) return filters.inboundIds.join(',');
    const nodeSet = new Set(filters.nodeIds);
    const nodeInboundIds = inbounds.filter((ib) => nodeSet.has(ib.nodeId ?? 0)).map((ib) => ib.id);
    const pool = filters.inboundIds.length
      ? nodeInboundIds.filter((id) => filters.inboundIds.includes(id))
      : nodeInboundIds;
    // Nothing matches the selected nodes: send an impossible id so the filter
    // yields an honest empty result instead of being silently ignored.
    return pool.length ? pool.join(',') : '-1';
  }, [filters.nodeIds, filters.inboundIds, inbounds]);

  useEffect(() => {
    // With no remembered size and no settings yet, any query we build would be a
    // guess, and issuing it costs a full server round trip that is thrown away as
    // soon as the real size arrives.
    if (resolvedPageSize === null) return;
    setQuery({
      page: currentPage,
      pageSize: tablePageSize,
      search: debouncedSearch,
      matchCase,
      matchWhole,
      filter: filters.buckets.join(','),
      protocol: filters.protocols.join(','),
      inbound: effectiveInboundCsv,
      expiryFrom: filters.expiryFrom,
      expiryTo: filters.expiryTo,
      usageFrom: gbToBytes(filters.usageFromGB),
      usageTo: gbToBytes(filters.usageToGB),
      autoRenew: filters.autoRenew || undefined,
      hasTgId: filters.hasTgId || undefined,
      hasComment: filters.hasComment || undefined,
      group: filters.groups.join(',') || undefined,
      showResellerClients,
      sort: sortColumn || undefined,
      order: sortOrder || undefined,
    });
  }, [
    setQuery,
    showResellerClients,
    resolvedPageSize,
    currentPage,
    tablePageSize,
    debouncedSearch,
    matchCase,
    matchWhole,
    filters,
    effectiveInboundCsv,
    sortColumn,
    sortOrder,
  ]);

  const activeCount = activeFilterCount(filters);

  // Row handlers take an email and look the row up here at call time. Keying
  // them on the record object instead would defeat the memoised cells: every
  // traffic push replaces the row object of every client whose counters moved,
  // so the memo would miss on exactly the rows that are busy. Reading through
  // the ref also means a modal opened mid-poll shows current usage.
  const clientsByEmail = useMemo(() => {
    const map = new Map<string, ClientRecord>();
    for (const c of clients) map.set(c.email, c);
    return map;
  }, [clients]);
  const rowsByEmail = useRef(clientsByEmail);
  useEffect(() => {
    rowsByEmail.current = clientsByEmail;
  }, [clientsByEmail]);

  const onlineSet = useMemo(() => new Set(onlines || []), [onlines]);
  const inboundsById = useMemo(() => {
    const out: Record<number, InboundOption> = {};
    for (const ib of inbounds) out[ib.id] = ib;
    return out;
  }, [inbounds]);

  const protocolOptions = useMemo(() => {
    const values = new Set<string>(
      (inbounds || []).map((i) => i.protocol).filter((x): x is string => !!x),
    );
    return [...values].sort();
  }, [inbounds]);

  const groupOptions = useMemo(() => {
    const values = new Set<string>(allGroups);
    for (const g of filters.groups) values.add(g);
    return [...values].sort((a, b) => a.localeCompare(b));
  }, [allGroups, filters.groups]);

  const isOnline = useCallback((email: string) => !!email && onlineSet.has(email), [onlineSet]);

  function inboundLabel(id: number) {
    const ib = inboundsById[id];
    return formatInboundLabel(ib?.tag, ib?.remark);
  }

  const clientBucket = useCallback(
    (row: ClientRecord | null | undefined): Bucket | null => {
      if (!row) return null;
      const traffic = row.traffic || {};
      const used = (traffic.up || 0) + (traffic.down || 0);
      const total = row.totalGB || 0;
      const now = Date.now();
      const expired = (row.expiryTime ?? 0) > 0 && (row.expiryTime ?? 0) <= now;
      const exhausted = total > 0 && used >= total;
      if (expired || exhausted) return 'depleted';
      if (!row.enable) return 'deactive';
      const nearExpiry =
        (row.expiryTime ?? 0) > 0 && (row.expiryTime ?? 0) - now < (expireDiff || 0);
      const nearLimit = total > 0 && total - used < (trafficDiff || 0);
      if (nearExpiry || nearLimit) return 'expiring';
      return 'active';
    },
    [expireDiff, trafficDiff],
  );

  function bucketBadgeStatus(bucket: Bucket | null): 'success' | 'warning' | 'error' | 'default' {
    switch (bucket) {
      case 'depleted':
        return 'error';
      case 'expiring':
        return 'warning';
      case 'active':
        return 'success';
      default:
        return 'default';
    }
  }

  // The list page renders rows the server already sorted, filtered, and
  // paginated. Local filtering is gone — keep the variable name so the rest
  // of the file (table dataSource, mobile cards, select-all) doesn't need
  // a rename.
  const filteredClients = clients;

  // Sort is server-side now; the page already arrives in the requested
  // order, so we just hand it through.
  const sortedClients = filteredClients;

  function remainingLabel(row: ClientRecord) {
    const total = row.totalGB || 0;
    if (total <= 0) return '∞';
    const used = (row.traffic?.up || 0) + (row.traffic?.down || 0);
    const r = total - used;
    return r > 0 ? SizeFormatter.sizeFormat(r) : '0';
  }

  function remainingColor(row: ClientRecord): string {
    const total = row.totalGB || 0;
    if (total <= 0) return 'purple';
    const used = (row.traffic?.up || 0) + (row.traffic?.down || 0);
    const ratio = used / total;
    if (ratio >= 1) return 'red';
    if (ratio >= 0.85) return 'orange';
    return 'green';
  }

  function expiryLabel(row: ClientRecord) {
    if (!row.expiryTime) return '∞';
    if (row.expiryTime < 0) {
      const days = Math.round(row.expiryTime / -86400000);
      return `${t('pages.clients.delayedStart')}: ${days}d`;
    }
    return IntlUtil.formatDate(row.expiryTime, datepicker);
  }

  function expiryRelative(row: ClientRecord) {
    if (!row.expiryTime) return '';
    if (row.expiryTime < 0) {
      const days = Math.round(row.expiryTime / -86400000);
      return `${days}d`;
    }
    return IntlUtil.formatRelativeTime(row.expiryTime);
  }

  function expiryColor(row: ClientRecord): string {
    if (!row.expiryTime) return 'purple';
    if (row.expiryTime < 0) return 'blue';
    const now = Date.now();
    if (row.expiryTime <= now) return 'red';
    if (row.expiryTime - now < 86400 * 1000 * 3) return 'orange';
    return 'green';
  }

  async function onToggleEnable(row: ClientRecord, next: boolean) {
    setTogglingEmail(row.email);
    try {
      const msg = await setEnable(row, next);
      if (!msg?.success) {
        messageApi.error(msg?.msg || t('somethingWentWrong'));
      }
    } finally {
      setTogglingEmail(null);
    }
  }

  // Row-action adapter: the Rebecca-style overflow menu works by email.
  const onRowToggleEnable = useCallback(
    (email: string, next: boolean) => {
      const row = rowsByEmail.current.get(email);
      if (row) void onToggleEnable(row, next);
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [setEnable, t],
  );

  function onAdd() {
    setFormMode('add');
    setEditingClient(null);
    setEditingAttachedIds([]);
    setEditingGroupIds([]);
    setEditingExternalLinks([]);
    setEditingTunnelAllowedIPs({});
    setEditingEmergencyQuota(undefined);
    setFormOpen(true);
  }

  const onEdit = useCallback(
    async (email: string) => {
      const row = rowsByEmail.current.get(email);
      if (!row) return;
      setFormMode('edit');
      // Paged list omits per-client secrets to keep the row payload tiny;
      // edit needs them, so fetch the full record first.
      const full = await hydrate(row.email);
      const merged: ClientRecord = full ? { ...row, ...full.client } : { ...row };
      setEditingClient(merged);
      const ids = full?.inboundIds ?? (Array.isArray(row.inboundIds) ? row.inboundIds : []);
      setEditingAttachedIds([...ids]);
      const gids = full?.groupIds ?? (Array.isArray(row.groupIds) ? row.groupIds : []);
      setEditingGroupIds([...gids]);
      setEditingExternalLinks(Array.isArray(full?.externalLinks) ? [...full.externalLinks] : []);
      setEditingTunnelAllowedIPs(full?.tunnelAllowedIPs ?? {});
      setEditingEmergencyQuota(full ? (full.emergencyQuotaBytes ?? 0) : undefined);
      setFormOpen(true);
    },
    [hydrate],
  );

  const onDelete = useCallback(
    (email: string) => {
      const row = rowsByEmail.current.get(email);
      if (!row) return;
      modal.confirm({
        title: t('pages.clients.deleteConfirmTitle', { email: row.email }),
        content: t('pages.clients.deleteConfirmContent'),
        okText: t('delete'),
        okType: 'danger',
        cancelText: t('cancel'),
        onOk: async () => {
          const msg = await remove(row.email);
          if (msg?.success) messageApi.success(t('pages.clients.toasts.deleted'));
        },
      });
    },
    [modal, t, remove, messageApi],
  );

  const onResetTraffic = useCallback(
    (email: string) => {
      const row = rowsByEmail.current.get(email);
      if (!row?.email) {
        messageApi.warning(t('pages.clients.resetNotPossible'));
        return;
      }
      modal.confirm({
        title: `${t('pages.inbounds.resetTraffic')} — ${row.email}`,
        content: t('pages.inbounds.resetTrafficContent'),
        okText: t('reset'),
        cancelText: t('cancel'),
        onOk: async () => {
          const msg = await resetTraffic(row);
          if (msg?.success) messageApi.success(t('pages.clients.toasts.trafficReset'));
        },
      });
    },
    [modal, t, resetTraffic, messageApi],
  );

  // Rebecca row-menu quick actions: one-click +GB / +days through the
  // bulkAdjust funnel (single email). Its result reports skipped rows
  // with reasons ("unlimited traffic" / "unlimited expiry"), which the
  // menu guards already prevent; surface them if they ever slip through.
  const onQuickAdd = useCallback(
    async (email: string, addDays: number, addBytes: number) => {
      const msg = await bulkAdjust([email], addDays, addBytes);
      if (!msg?.success) {
        messageApi.error(msg?.msg || t('somethingWentWrong'));
        return;
      }
      const skipped = msg.obj?.skipped ?? [];
      if (skipped.length > 0) {
        messageApi.warning(skipped[0]?.reason || t('somethingWentWrong'));
        return;
      }
      messageApi.success(
        addBytes > 0
          ? t('pages.clients.toasts.quickTrafficAdded', {
              email,
              gb: Math.round(addBytes / (1024 * 1024 * 1024)),
            })
          : t('pages.clients.toasts.quickDaysAdded', { email, days: addDays }),
      );
    },
    [bulkAdjust, messageApi, t],
  );

  const onRevokeSub = useCallback(
    (email: string) => {
      const row = rowsByEmail.current.get(email);
      if (!row) return;
      modal.confirm({
        title: t('pages.clients.revokeSubConfirmTitle', { email: row.email }),
        content: t('pages.clients.revokeSubConfirmContent'),
        okText: t('pages.clients.revokeSub'),
        okType: 'danger',
        cancelText: t('cancel'),
        onOk: async () => {
          const msg = await revokeSub(row.email);
          if (msg?.success) messageApi.success(t('pages.clients.toasts.subRevoked'));
        },
      });
    },
    [modal, t, revokeSub, messageApi],
  );

  const onGetIps = useCallback((email: string) => {
    setIpsEmail(email);
  }, []);

  const onShowInfo = useCallback(
    async (email: string) => {
      const row = rowsByEmail.current.get(email);
      if (!row) return;
      const full = await hydrate(row.email);
      setInfoClient(full ? { ...row, ...full.client, inboundIds: full.inboundIds } : row);
      setViewingTunnelAllowedIPs(full?.tunnelAllowedIPs ?? {});
      setInfoOpen(true);
    },
    [hydrate],
  );

  const onShowQr = useCallback(
    async (email: string) => {
      const row = rowsByEmail.current.get(email);
      if (!row) return;
      const full = await hydrate(row.email);
      setQrClient(full ? { ...row, ...full.client, inboundIds: full.inboundIds } : row);
      setViewingTunnelAllowedIPs(full?.tunnelAllowedIPs ?? {});
      setQrOpen(true);
    },
    [hydrate],
  );

  const [refreshing, setRefreshing] = useState(false);
  const onRefreshClick = useCallback(async () => {
    setRefreshing(true);
    try {
      await Promise.all([refresh(), refetchHosts()]);
    } finally {
      setRefreshing(false);
    }
  }, [refresh, refetchHosts]);

  const openText = useCallback((opts: { title: string; content: string; fileName?: string }) => {
    setTextTitle(opts.title);
    setTextContent(opts.content);
    setTextFileName(opts.fileName || '');
    setTextOpen(true);
  }, []);

  const openPrompt = useCallback(
    (opts: {
      title: string;
      okText?: string;
      value?: string;
      confirm: (value: string) => Promise<boolean | void> | boolean | void;
    }) => {
      setPromptTitle(opts.title);
      setPromptOkText(opts.okText || t('confirm'));
      setPromptInitial(opts.value || '');
      setPromptHandler(() => opts.confirm);
      setPromptOpen(true);
    },
    [t],
  );

  const onPromptConfirm = useCallback(
    async (value: string) => {
      if (!promptHandler) {
        setPromptOpen(false);
        return;
      }
      setPromptLoading(true);
      try {
        const ok = await promptHandler(value);
        if (ok !== false) setPromptOpen(false);
      } finally {
        setPromptLoading(false);
      }
    },
    [promptHandler],
  );

  function onResetAllTraffics() {
    modal.confirm({
      title: t('pages.clients.resetAllTrafficsTitle'),
      content: t('pages.clients.resetAllTrafficsContent'),
      okText: t('reset'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await resetAllTraffics();
        if (msg?.success) messageApi.success(t('pages.clients.toasts.allTrafficsReset'));
      },
    });
  }

  function onDelDepleted() {
    modal.confirm({
      title: t('pages.clients.delDepletedConfirmTitle'),
      content: t('pages.clients.delDepletedConfirmContent'),
      okText: t('delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await delDepleted();
        if (msg?.success) {
          const deleted = msg.obj?.deleted ?? 0;
          messageApi.success(t('pages.clients.toasts.delDepleted', { count: deleted }));
        }
      },
    });
  }

  function onDeleteOrphans() {
    modal.confirm({
      title: t('pages.clients.delOrphansConfirmTitle'),
      content: t('pages.clients.delOrphansConfirmContent'),
      okText: t('delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await delOrphans();
        if (msg?.success) {
          const deleted = msg.obj?.deleted ?? 0;
          messageApi.success(t('pages.clients.toasts.delOrphans', { count: deleted }));
        }
      },
    });
  }

  async function onExportClients() {
    const items = await exportClients();
    if (!items) return;
    openText({
      title: t('pages.clients.exportClients'),
      content: JSON.stringify(items, null, 2),
      fileName: 'clients-export.json',
    });
  }

  function onImportClients() {
    openPrompt({
      title: t('pages.clients.importClients'),
      okText: t('pages.clients.import'),
      value: '',
      confirm: async (value) => {
        const msg = await importClients(value);
        if (!msg?.success) return false;
        const created = msg.obj?.created ?? 0;
        const skipped = msg.obj?.skipped ?? [];
        if (skipped.length === 0) {
          messageApi.success(t('pages.clients.toasts.imported', { count: created }));
        } else {
          const firstError = skipped[0]?.reason ?? '';
          messageApi.warning(
            firstError
              ? `${t('pages.clients.toasts.importedMixed', { ok: created, failed: skipped.length })} — ${firstError}`
              : t('pages.clients.toasts.importedMixed', { ok: created, failed: skipped.length }),
          );
        }
        return true;
      },
    });
  }

  function onBulkUngroup() {
    const emails = [...selectedRowKeys];
    if (emails.length === 0) return;
    modal.confirm({
      title: t('pages.clients.ungroupConfirmTitle', { count: emails.length }),
      content: t('pages.clients.ungroupConfirmContent'),
      okText: t('confirm'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await bulkRemoveFromGroup(emails);
        if (msg?.success) {
          setSelectedRowKeys([]);
          const affected =
            (msg.obj as { affected?: number } | undefined)?.affected ?? emails.length;
          messageApi.success(t('pages.clients.ungroupSuccessToast', { count: affected }));
        }
      },
    });
  }

  function onBulkSetEnable(enable: boolean) {
    const emails = [...selectedRowKeys];
    if (emails.length === 0) return;
    modal.confirm({
      title: t(
        enable ? 'pages.clients.bulkEnableConfirmTitle' : 'pages.clients.bulkDisableConfirmTitle',
        { count: emails.length },
      ),
      content: t(
        enable
          ? 'pages.clients.bulkEnableConfirmContent'
          : 'pages.clients.bulkDisableConfirmContent',
      ),
      okText: t('confirm'),
      okType: enable ? 'primary' : 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = enable ? await bulkEnable(emails) : await bulkDisable(emails);
        setSelectedRowKeys([]);
        const changed = msg?.obj?.changed ?? 0;
        const skipped = msg?.obj?.skipped ?? [];
        const failed = skipped.length;
        const firstError = skipped[0]?.reason ?? msg?.msg ?? '';
        const okKey = enable
          ? 'pages.clients.toasts.bulkEnabled'
          : 'pages.clients.toasts.bulkDisabled';
        const mixedKey = enable
          ? 'pages.clients.toasts.bulkEnabledMixed'
          : 'pages.clients.toasts.bulkDisabledMixed';
        if (failed === 0 && msg?.success) {
          messageApi.success(t(okKey, { count: changed }));
        } else {
          messageApi.warning(
            firstError
              ? `${t(mixedKey, { ok: changed, failed })} — ${firstError}`
              : t(mixedKey, { ok: changed, failed }),
          );
        }
      },
    });
  }

  function onBulkDelete() {
    const emails = [...selectedRowKeys];
    if (emails.length === 0) return;
    modal.confirm({
      title: t('pages.clients.bulkDeleteConfirmTitle', { count: emails.length }),
      content: t('pages.clients.bulkDeleteConfirmContent'),
      okText: t('delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await bulkDelete(emails);
        setSelectedRowKeys([]);
        const ok = msg?.obj?.deleted ?? 0;
        const skipped = msg?.obj?.skipped ?? [];
        const failed = skipped.length;
        const firstError = skipped[0]?.reason ?? msg?.msg ?? '';
        if (failed === 0 && msg?.success) {
          messageApi.success(t('pages.clients.toasts.bulkDeleted', { count: ok }));
        } else {
          messageApi.warning(
            firstError
              ? `${t('pages.clients.toasts.bulkDeletedMixed', { ok, failed })} — ${firstError}`
              : t('pages.clients.toasts.bulkDeletedMixed', { ok, failed }),
          );
        }
      },
    });
  }

  const onSave = useCallback(
    async (
      payload:
        | Record<string, unknown>
        | { client: Record<string, unknown>; inboundIds: number[]; groupIds: number[] },
      meta:
        | { isEdit: false; email: string; externalLinks: ExternalLinkInput[] }
        | {
            isEdit: true;
            email: string;
            groups: number[];
            externalLinks: ExternalLinkInput[];
          },
    ) => {
      if (!meta.isEdit) {
        const createMsg = await create(payload);
        if (!createMsg?.success) return createMsg;
        if (meta.email && meta.externalLinks.length > 0) {
          const r = await setExternalLinks(meta.email, meta.externalLinks);
          if (!r?.success) return r;
        }
        return createMsg;
      }
      const updateMsg = await update(meta.email, payload);
      if (!updateMsg?.success) return updateMsg;
      const rawEmail = (payload as { email?: unknown }).email;
      const emailKey =
        typeof rawEmail === 'string' && rawEmail.trim() ? rawEmail.trim() : meta.email;
      // Group model: replace the group assignment wholesale; the server
      // reconciles the client's inbounds to the groups' union.
      const gr = await setGroups(emailKey, meta.groups || []);
      if (!gr?.success) return gr;
      // Always replace the client's external links (an empty set clears them).
      const r = await setExternalLinks(emailKey, meta.externalLinks);
      if (!r?.success) return r;
      return updateMsg;
    },
    [create, update, setGroups, setExternalLinks],
  );

  const pageClass = useMemo(() => {
    const classes = ['clients-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const onTableChange: NonNullable<TableProps<ClientRecord>['onChange']> = (pag) => {
    if (pag?.current) setCurrentPage(pag.current);
    if (pag?.pageSize) setPageSizeChoice(pag.pageSize);
  };

  const baseColumns = useMemo<ColumnsType<ClientRecord>>(
    () => [
      {
        // Rebecca's Users table leads with an Online column: a dot plus the
        // word Online/Offline. Status lives in its own column (below).
        title: t('pages.clients.online'),
        key: 'online',
        width: 100,
        render: (_v, record) => {
          const lastOnline = record.traffic?.lastOnline ?? 0;
          const lastSubFetch = record.traffic?.lastSubFetch ?? 0;
          const lastOnlineTitle = `${t('lastOnline')}: ${lastOnline > 0 ? IntlUtil.formatDate(lastOnline, datepicker) : '-'}\n${t('lastSubFetch')}: ${lastSubFetch > 0 ? IntlUtil.formatDate(lastSubFetch, datepicker) : '-'}`;
          const online = !!record.enable && isOnline(record.email);
          return (
            <Tooltip title={lastOnlineTitle}>
              <span className="online-cell">
                <span className={`online-dot${online ? ' is-online' : ''}`} />
                {online ? t('pages.clients.online') : t('pages.clients.offline')}
              </span>
            </Tooltip>
          );
        },
      },
      {
        title: t('pages.clients.client'),
        key: 'email',
        width: 220,
        render: (_v, record) => (
          <div className="email-cell">
            <span className="email">{record.email}</span>
            {record.subId && (
              <span className="sub" title={record.subId}>
                {record.subId}
              </span>
            )}
            <ClientCardComment comment={record.comment} className="sub" />
          </div>
        ),
      },
      {
        // Rebecca renders status as plain coloured text, not a badge.
        title: t('pages.rebecca.status'),
        key: 'status',
        width: 110,
        render: (_v, record) => {
          const bucket = clientBucket(record);
          if (!record.enable)
            return <span className="client-status-text is-disabled">{t('disabled')}</span>;
          if (bucket === 'depleted')
            return <span className="client-status-text is-depleted">{t('depleted')}</span>;
          if (bucket === 'expiring')
            return <span className="client-status-text is-expiring">{t('depletingSoon')}</span>;
          return <span className="client-status-text is-active">{t('subscription.active')}</span>;
        },
      },
      {
        title: t('pages.clients.group'),
        key: 'group',
        width: 130,
        hidden: allGroups.length === 0,
        render: (_v, record) => {
          if (!record.group) return <Typography.Text type="secondary">—</Typography.Text>;
          const isActive = filters.groups.includes(record.group);
          const filterByGroup = () => {
            if (!isActive) setFilters({ ...filters, groups: [...filters.groups, record.group!] });
          };
          return (
            <Tag
              color="geekblue"
              style={{ margin: 0, cursor: 'pointer', opacity: isActive ? 0.6 : 1 }}
              role="button"
              tabIndex={0}
              onClick={(e) => {
                e.stopPropagation();
                filterByGroup();
              }}
              onKeyDown={activateOnKey(filterByGroup)}
            >
              {record.group}
            </Tag>
          );
        },
      },
      {
        // Rebecca's "Service" column: the inbound groups this client belongs
        // to (the 7 Dec group model). Legacy rows without groups fall back
        // to the attached-inbound chips.
        title: t('pages.rebecca.services'),
        key: 'inboundIds',
        width: 170,
        render: (_v, record) => {
          return (
            <ClientServiceCell
              groupIds={record.groupIds || EMPTY_GROUP_IDS}
              groupNamesById={groupNamesById}
              fallback={
                <ClientInboundChips
                  ids={record.inboundIds || EMPTY_INBOUND_IDS}
                  inboundsById={inboundsById}
                  protocolColors={INBOUND_PROTOCOL_COLORS}
                  chipLimit={INBOUND_CHIP_LIMIT}
                />
              }
            />
          );
        },
      },
      {
        title: t('pages.clients.traffic'),
        key: 'traffic',
        width: 300,
        render: (_v, record) => (
          <ClientTrafficCell
            up={record.traffic?.up}
            down={record.traffic?.down}
            total={record.totalGB}
            enabled={record.enable}
            trafficDiff={trafficDiff}
          />
        ),
      },
      {
        title: t('pages.clients.speed'),
        key: 'speed',
        width: SPEED_COLUMN_WIDTH,
        align: 'center',
        render: (_v, record) => {
          const speed = clientSpeed[record.email];
          if (!isActiveSpeed(speed)) {
            return (
              <Tag color="default" className={SPEED_TAG_CLASS_NAME} style={SPEED_TAG_STYLE}>
                —
              </Tag>
            );
          }
          return <ClientSpeedTag speed={speed} tableCell />;
        },
      },
      {
        title: t('pages.clients.remaining'),
        key: 'remaining',
        width: 130,
        render: (_v, record) => <Tag color={remainingColor(record)}>{remainingLabel(record)}</Tag>,
      },
      {
        title: t('pages.clients.duration'),
        key: 'expiryTime',
        width: 130,
        render: (_v, record) => (
          <Tooltip title={expiryLabel(record)}>
            <Tag color={expiryColor(record)}>
              {record.expiryTime ? expiryRelative(record) : '∞'}
            </Tag>
          </Tooltip>
        ),
      },
      {
        // Rebecca's Users table shows when the user was created; PW
        // sorted by createdAt without ever displaying it (wave-1).
        title: t('pages.clients.createdAt'),
        key: 'createdAt',
        width: 130,
        render: (_v, record) =>
          record.createdAt ? (
            IntlUtil.formatDate(record.createdAt, datepicker)
          ) : (
            <Typography.Text type="secondary">—</Typography.Text>
          ),
      },
      {
        // Rebecca places the action icons at the end of the row.
        title: t('pages.clients.actions'),
        key: 'actions',
        width: 200,
        render: (_v, record) => (
          <ClientRowActions
            email={record.email}
            enable={!!record.enable}
            totalGB={record.totalGB || 0}
            expiryTime={record.expiryTime || 0}
            subLink={
              subSettings?.enable && subSettings?.subURI && record.subId
                ? subSettings.subURI + record.subId
                : null
            }
            onShowQr={onShowQr}
            onShowInfo={onShowInfo}
            onResetTraffic={onResetTraffic}
            onEdit={onEdit}
            onDelete={onDelete}
            onToggleEnable={onRowToggleEnable}
            onShowSubLinks={(email) => openSubLinks([email])}
            onQuickAdd={onQuickAdd}
            onRevokeSub={onRevokeSub}
            onGetIps={onGetIps}
          />
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [
      t,
      clientBucket,
      isOnline,
      inboundsById,
      groupNamesById,
      subSettings,
      filters,
      allGroups,
      datepicker,
      trafficDiff,
      clientSpeed,
      onRowToggleEnable,
      openSubLinks,
      onQuickAdd,
      onRevokeSub,
      onGetIps,
    ],
  );

  const [hiddenColumns, setHiddenColumns] = useHiddenClientColumns();

  const columnOptions = useMemo(() => clientColumnOptions(baseColumns), [baseColumns]);
  const columns = useMemo(
    () => hideClientColumns(baseColumns, hiddenColumns),
    [baseColumns, hiddenColumns],
  );

  const rowClassName = useCallback(
    (record: ClientRecord) => {
      const bucket = clientBucket(record);
      if (bucket === 'depleted') return 'client-row-depleted';
      if (bucket === 'expiring') return 'client-row-expiring';
      return '';
    },
    [clientBucket],
  );

  const tablePagination = {
    current: currentPage,
    pageSize: tablePageSize,
    total: filtered,
    showSizeChanger: filtered > 10,
    pageSizeOptions: ['10', '25', '50', '100', '200'],
    hideOnSinglePage: filtered <= tablePageSize,
    showTotal: (n: number) => `${n}`,
  };

  const rowSelection = {
    selectedRowKeys,
    onChange: (keys: React.Key[]) => setSelectedRowKeys(keys as string[]),
  };

  function toggleSelect(email: string, checked: boolean) {
    setSelectedRowKeys((prev) => {
      const next = new Set(prev);
      if (checked) next.add(email);
      else next.delete(email);
      return Array.from(next);
    });
  }

  function selectAll(checked: boolean) {
    setSelectedRowKeys(checked ? filteredClients.map((c) => c.email) : []);
  }

  const allSelected =
    filteredClients.length > 0 && selectedRowKeys.length === filteredClients.length;
  const someSelected =
    selectedRowKeys.length > 0 && selectedRowKeys.length < filteredClients.length;

  const isOnlyBucket = (bucket: string) =>
    filters.buckets.length === 1 && filters.buckets[0] === bucket;

  // Clicking the card that is already the sole status filter clears it again.
  function selectBucket(bucket: string | null) {
    const buckets = bucket && !isOnlyBucket(bucket) ? [bucket] : [];
    setFilters({ ...filters, buckets });
  }

  // Rebecca's overview band shows the listed users' usage plus an average.
  const listedUsage = useMemo(
    () =>
      filteredClients.reduce(
        (sum, c) => sum + (c.traffic?.up ?? 0) + (c.traffic?.down ?? 0),
        0,
      ),
    [filteredClients],
  );
  const bandPct = (n: number) =>
    summary.total > 0 ? Math.round((n / summary.total) * 100) : 0;
  const filtersActive = activeCount > 0 || debouncedSearch.trim().length > 0;

  function clearOneFilter<K extends keyof ClientFilters>(key: K) {
    if (key === 'expiryFrom' || key === 'expiryTo') {
      setFilters({ ...filters, expiryFrom: undefined, expiryTo: undefined });
      return;
    }
    if (key === 'usageFromGB' || key === 'usageToGB') {
      setFilters({ ...filters, usageFromGB: undefined, usageToGB: undefined });
      return;
    }
    setFilters({ ...filters, [key]: emptyFilters()[key] });
  }

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      {modalContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />

        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin
              aria-live="off"
              spinning={!fetched || !hostsFetched}
              delay={200}
              description={t('loading')}
              size="large"
            >
              {!fetched || !hostsFetched ? (
                <div className="loading-spacer" />
              ) : fetchError || hostsError ? (
                <Result
                  status="error"
                  title={t('somethingWentWrong')}
                  subTitle={fetchError || hostsError}
                  extra={
                    <Button type="primary" loading={refreshing} onClick={onRefreshClick}>
                      {t('refresh')}
                    </Button>
                  }
                />
              ) : (
                <Row gutter={[isMobile ? 8 : 16, isMobile ? 8 : 12]}>
                  <Col span={24}>
                    <Card size="small" hoverable className="rb-header-card" styles={{ body: { padding: 0 } }}>
                      <OverviewBand
                        total={{
                          label: t('clients'),
                          value: summary.total,
                          caption: filtersActive
                            ? t('pages.clients.showingCount', { shown: filtered, total })
                            : undefined,
                          onClick: () => selectBucket(null),
                        }}
                        rows={[
                          {
                            dotColor: 'var(--ant-color-primary)',
                            label: t('online'),
                            value: summary.onlineCount,
                            caption: t('pages.rebecca.percentOfUsers', {
                              percent: bandPct(summary.onlineCount),
                            }),
                            onClick: () => selectBucket('online'),
                            active: isOnlyBucket('online'),
                            popover: (
                              <ClientEmailList emails={summary.online} total={summary.onlineCount} />
                            ),
                          },
                          {
                            dotColor: 'var(--ant-color-success)',
                            label: t('subscription.active'),
                            value: summary.active,
                            caption: t('pages.rebecca.percentOfUsers', {
                              percent: bandPct(summary.active),
                            }),
                            onClick: () => selectBucket('active'),
                            active: isOnlyBucket('active'),
                          },
                        ]}
                        distribution={{
                          segments: [
                            {
                              label: t('subscription.active'),
                              count: summary.active,
                              color: 'var(--ant-color-success)',
                              onClick: () => selectBucket('active'),
                              active: isOnlyBucket('active'),
                            },
                            {
                              label: t('depleted'),
                              count: summary.depletedCount,
                              color: 'var(--ant-color-error)',
                              onClick: () => selectBucket('depleted'),
                              active: isOnlyBucket('depleted'),
                              popover: (
                                <ClientEmailList
                                  emails={summary.depleted}
                                  total={summary.depletedCount}
                                />
                              ),
                            },
                            {
                              label: t('depletingSoon'),
                              count: summary.expiringCount,
                              color: 'var(--ant-color-warning)',
                              onClick: () => selectBucket('expiring'),
                              active: isOnlyBucket('expiring'),
                              popover: (
                                <ClientEmailList
                                  emails={summary.expiring}
                                  total={summary.expiringCount}
                                />
                              ),
                            },
                            {
                              label: t('disabled'),
                              count: summary.deactiveCount,
                              color: 'var(--ant-color-text-quaternary)',
                              onClick: () => selectBucket('deactive'),
                              active: isOnlyBucket('deactive'),
                              popover: (
                                <ClientEmailList
                                  emails={summary.deactive}
                                  total={summary.deactiveCount}
                                />
                              ),
                            },
                          ],
                        }}
                        extra={{
                          label: filtersActive
                            ? t('pages.rebecca.filteredUsage')
                            : t('pages.rebecca.listedUsage'),
                          value: SizeFormatter.sizeFormat(listedUsage),
                          caption: `${SizeFormatter.sizeFormat(
                            filteredClients.length > 0 ? listedUsage / filteredClients.length : 0,
                          )} ${t('pages.rebecca.avgPerUser')}`,
                        }}
                      />
                      <div className="rb-toolbar">
                        <Input
                          value={searchKey}
                          onChange={(e) => setSearchKey(e.target.value)}
                          placeholder={t('pages.clients.searchPlaceholder')}
                          allowClear
                          prefix={<SearchOutlined aria-hidden />}
                          size={isMobile ? 'small' : 'middle'}
                          style={{ maxWidth: 320, flex: '1 1 200px' }}
                          aria-label={t('search')}
                        />
                        <Tooltip title={t('pages.clients.matchCase')}>
                          <Button
                            size="small"
                            type={matchCase ? 'primary' : 'default'}
                            ghost={matchCase}
                            aria-pressed={matchCase}
                            onClick={() => setMatchCase((v) => !v)}
                          >
                            Aa
                          </Button>
                        </Tooltip>
                        <Tooltip title={t('pages.clients.matchWholeWord')}>
                          <Button
                            size="small"
                            type={matchWhole ? 'primary' : 'default'}
                            ghost={matchWhole}
                            aria-pressed={matchWhole}
                            onClick={() => setMatchWhole((v) => !v)}
                            style={{ textDecoration: 'underline' }}
                          >
                            W
                          </Button>
                        </Tooltip>
                        <Select
                          value={sortValueFor(sortColumn, sortOrder)}
                          aria-label={t('sort')}
                          size={isMobile ? 'small' : 'middle'}
                          suffix={<SortAscendingOutlined aria-hidden />}
                          style={{ minWidth: isMobile ? 130 : 190 }}
                          onChange={(value) => {
                            const opt = SORT_OPTIONS.find((o) => o.value === value);
                            setSortColumn(opt?.column ?? null);
                            setSortOrder(opt?.order ?? null);
                          }}
                          options={SORT_OPTIONS.map((o) => ({
                            value: o.value,
                            label: t(o.labelKey),
                          }))}
                        />
                        <Badge count={activeCount} size="small" offset={[-4, 4]}>
                          <Button
                            icon={<FilterOutlined aria-hidden />}
                            size={isMobile ? 'small' : 'middle'}
                            onClick={() => setFilterDrawerOpen(true)}
                            type={activeCount > 0 ? 'primary' : 'default'}
                            aria-label={t('filter')}
                          >
                            {!isMobile && t('filter')}
                          </Button>
                        </Badge>
                        {!isMobile && (
                          <ClientColumnPicker
                            options={columnOptions}
                            hidden={hiddenColumns}
                            onChange={setHiddenColumns}
                          />
                        )}
                        {activeCount > 0 && (
                          <Button
                            size={isMobile ? 'small' : 'middle'}
                            onClick={() => setFilters(emptyFilters())}
                          >
                            {t('pages.clients.clearAllFilters')}
                          </Button>
                        )}
                        <span className="rb-toolbar-spacer" />
                        <span className="rb-toolbar-switch">
                          <Switch
                            size="small"
                            checked={showResellerClients}
                            onChange={(v) => {
                              setShowResellerClients(v);
                            }}
                          />
                          {t('pages.clients.showResellerClients')}
                        </span>
                        <Dropdown
                          trigger={['click']}
                          placement="bottomRight"
                          menu={{
                            items: [
                              {
                                key: 'bulk',
                                icon: <UsergroupAddOutlined aria-hidden />,
                                label: t('pages.clients.bulk'),
                                onClick: () => setBulkAddOpen(true),
                              },
                              {
                                key: 'export',
                                icon: <DownloadOutlined aria-hidden />,
                                label: t('pages.clients.exportClients'),
                                onClick: onExportClients,
                              },
                              {
                                key: 'import',
                                icon: <UploadOutlined aria-hidden />,
                                label: t('pages.clients.importClients'),
                                onClick: onImportClients,
                              },
                              {
                                key: 'resetAll',
                                icon: <RetweetOutlined aria-hidden />,
                                label: t('pages.clients.resetAllTraffics'),
                                onClick: onResetAllTraffics,
                              },
                              { type: 'divider' as const },
                              {
                                key: 'delDepleted',
                                icon: <RestOutlined aria-hidden />,
                                label: t('pages.clients.delDepleted'),
                                danger: true,
                                onClick: onDelDepleted,
                              },
                              {
                                key: 'delOrphans',
                                icon: <DisconnectOutlined aria-hidden />,
                                label: t('pages.clients.delOrphans'),
                                danger: true,
                                onClick: onDeleteOrphans,
                              },
                            ],
                          }}
                        >
                          <Button icon={<MoreOutlined aria-hidden />} aria-label={t('more')}>
                            {!isMobile && t('more')}
                          </Button>
                        </Dropdown>
                        <Button
                          icon={<ReloadOutlined aria-hidden />}
                          loading={refreshing}
                          onClick={onRefreshClick}
                          aria-label={t('refresh')}
                        >
                          {!isMobile && t('refresh')}
                        </Button>
                        <Button
                          type="primary"
                          icon={<PlusOutlined aria-hidden />}
                          onClick={onAdd}
                          aria-label={t('pages.clients.addClients')}
                        >
                          {!isMobile && t('pages.clients.addClients')}
                        </Button>
                      </div>
                    </Card>
                  </Col>

                                    <Col span={24}>
                    <Card size="small" hoverable className="rb-table-card">
                      {selectedRowKeys.length > 0 && (
                        <div className="rb-bulk-bar">
                          <span className="rb-bulk-count">
                            {t('pages.clients.selectedCount', { count: selectedRowKeys.length })}
                          </span>
                          <Button size="small" onClick={() => onBulkSetEnable(true)}>
                            {t('pages.clients.enable')}
                          </Button>
                          <Button size="small" onClick={() => onBulkSetEnable(false)}>
                            {t('pages.clients.disable')}
                          </Button>
                          <Button size="small" onClick={() => setBulkAdjustOpen(true)}>
                            {t('pages.clients.adjust')}
                          </Button>
                          <Button size="small" onClick={() => setBulkAttachOpen(true)}>
                            {t('pages.clients.attach')}
                          </Button>
                          <Button size="small" onClick={() => setBulkDetachOpen(true)}>
                            {t('pages.clients.detach')}
                          </Button>
                          <Button size="small" onClick={onBulkUngroup}>
                            {t('pages.clients.ungroup')}
                          </Button>
                          <Button size="small" onClick={() => openSubLinks(selectedRowKeys)}>
                            {t('pages.clients.subLinks')}
                          </Button>
                          <Button
                            size="small"
                            danger
                            onClick={onBulkDelete}
                            style={{ marginInlineStart: 'auto' }}
                          >
                            {t('delete')}
                          </Button>
                          <Button
                            size="small"
                            type="text"
                            icon={<CloseOutlined aria-hidden />}
                            aria-label={t('close')}
                            onClick={() => setSelectedRowKeys([])}
                          />
                        </div>
                      )}
                      {activeCount > 0 && (
                        <div className="filter-chips">
                          {filters.buckets.map((b) => (
                            <Tag
                              key={`b-${b}`}
                              closable
                              onClose={() =>
                                setFilters({
                                  ...filters,
                                  buckets: filters.buckets.filter((x) => x !== b),
                                })
                              }
                            >
                              {bucketChipLabel(b, t)}
                            </Tag>
                          ))}
                          {filters.protocols.map((p) => (
                            <Tag
                              key={`p-${p}`}
                              closable
                              color="blue"
                              onClose={() =>
                                setFilters({
                                  ...filters,
                                  protocols: filters.protocols.filter((x) => x !== p),
                                })
                              }
                            >
                              {p}
                            </Tag>
                          ))}
                          {filters.inboundIds.map((id) => (
                            <Tag
                              key={`i-${id}`}
                              closable
                              color="cyan"
                              onClose={() =>
                                setFilters({
                                  ...filters,
                                  inboundIds: filters.inboundIds.filter((x) => x !== id),
                                })
                              }
                            >
                              {inboundLabel(id)}
                            </Tag>
                          ))}
                          {filters.groups.map((g) => (
                            <Tag
                              key={`g-${g}`}
                              closable
                              color="geekblue"
                              onClose={() =>
                                setFilters({
                                  ...filters,
                                  groups: filters.groups.filter((x) => x !== g),
                                })
                              }
                            >
                              {t('pages.clients.group')}: {g}
                            </Tag>
                          ))}
                          {(filters.expiryFrom || filters.expiryTo) && (
                            <Tag
                              closable
                              color="purple"
                              onClose={() => clearOneFilter('expiryFrom')}
                            >
                              {t('pages.clients.expiryTime')}:{' '}
                              {filters.expiryFrom
                                ? IntlUtil.formatDate(filters.expiryFrom, datepicker)
                                : '…'}
                              {' → '}
                              {filters.expiryTo
                                ? IntlUtil.formatDate(filters.expiryTo, datepicker)
                                : '…'}
                            </Tag>
                          )}
                          {(filters.usageFromGB || filters.usageToGB) && (
                            <Tag
                              closable
                              color="orange"
                              onClose={() => clearOneFilter('usageFromGB')}
                            >
                              {t('pages.clients.traffic')}: {filters.usageFromGB ?? 0}
                              {filters.usageToGB ? `–${filters.usageToGB}` : '+'} GB
                            </Tag>
                          )}
                          {filters.autoRenew && (
                            <Tag closable color="gold" onClose={() => clearOneFilter('autoRenew')}>
                              {t('pages.clients.renew')}:{' '}
                              {filters.autoRenew === 'on' ? t('enabled') : t('disabled')}
                            </Tag>
                          )}
                          {filters.hasTgId && (
                            <Tag closable onClose={() => clearOneFilter('hasTgId')}>
                              {t('pages.clients.telegramId')}:{' '}
                              {filters.hasTgId === 'yes'
                                ? t('pages.clients.has')
                                : t('pages.clients.hasNot')}
                            </Tag>
                          )}
                          {filters.hasComment && (
                            <Tag closable onClose={() => clearOneFilter('hasComment')}>
                              {t('pages.clients.comment')}:{' '}
                              {filters.hasComment === 'yes'
                                ? t('pages.clients.has')
                                : t('pages.clients.hasNot')}
                            </Tag>
                          )}
                        </div>
                      )}

                      {!isMobile ? (
                        <Table<ClientRecord>
                          columns={columns}
                          dataSource={sortedClients}
                          loading={transitioning}
                          rowKey="email"
                          rowSelection={rowSelection}
                          rowClassName={rowClassName}
                          pagination={tablePagination}
                          size="small"
                          scroll={{ x: 'max-content' }}
                          onChange={onTableChange}
                          locale={{
                            emptyText: (
                              <div className="clients-empty">
                                <TeamOutlined
                                  aria-hidden
                                  style={{ fontSize: 32, marginBottom: 8 }}
                                />
                                <div>{t('noData')}</div>
                              </div>
                            ),
                          }}
                        />
                      ) : (
                        <Spin aria-live="off" spinning={transitioning}>
                          <div className="client-cards">
                            {filteredClients.length > 0 && (
                              <div className="card-bulk-bar">
                                <Checkbox
                                  checked={allSelected}
                                  indeterminate={someSelected}
                                  onChange={(e) => selectAll(e.target.checked)}
                                >
                                  {t('pages.clients.selectAll')}
                                </Checkbox>
                                {selectedRowKeys.length > 0 && (
                                  <span className="bulk-count">{selectedRowKeys.length}</span>
                                )}
                              </div>
                            )}
                            {filteredClients.length === 0 && (
                              <div className="card-empty">
                                <TeamOutlined aria-hidden style={{ fontSize: 28, opacity: 0.5 }} />
                                <div>{t('noData')}</div>
                              </div>
                            )}
                            {filteredClients.length > 0 && (
                              <div className="card-pagination">
                                <Pagination
                                  current={currentPage}
                                  pageSize={tablePageSize}
                                  total={filtered}
                                  showSizeChanger={filtered > 10}
                                  pageSizeOptions={['10', '25', '50', '100', '200']}
                                  hideOnSinglePage={filtered <= tablePageSize}
                                  size="small"
                                  showTotal={(n) => `${n}`}
                                  onChange={(p, s) => {
                                    setCurrentPage(p);
                                    if (s && s !== tablePageSize) setPageSizeChoice(s);
                                  }}
                                />
                              </div>
                            )}
                            {filteredClients.map((row) => {
                              const bucket = clientBucket(row);
                              const cardClass = ['client-card'];
                              if (selectedRowKeys.includes(row.email))
                                cardClass.push('is-selected');
                              if (bucket === 'depleted' || bucket === 'expiring')
                                cardClass.push(`is-${bucket}`);
                              return (
                                <div key={row.email} className={cardClass.join(' ')}>
                                  <div className="card-head">
                                    <Checkbox
                                      checked={selectedRowKeys.includes(row.email)}
                                      onChange={(e) => toggleSelect(row.email, e.target.checked)}
                                    />
                                    {row.enable && bucket !== 'depleted' && isOnline(row.email) ? (
                                      <span className="online-dot" style={{ marginInlineEnd: 0 }} />
                                    ) : (
                                      <Badge status={bucketBadgeStatus(bucket)} />
                                    )}
                                    <span className="tag-name">{row.email}</span>
                                    {bucket === 'depleted' && (
                                      <Tag color="red" className="status-tag">
                                        {t('depleted')}
                                      </Tag>
                                    )}
                                    {bucket === 'expiring' && (
                                      <Tag color="orange" className="status-tag">
                                        {t('depletingSoon')}
                                      </Tag>
                                    )}
                                    <div className="card-actions">
                                      <Tooltip title={t('pages.clients.clientInfo')}>
                                        <Button
                                          type="text"
                                          size="small"
                                          className="row-action-trigger"
                                          icon={<InfoCircleOutlined aria-hidden />}
                                          aria-label={t('pages.clients.clientInfo')}
                                          onClick={() => onShowInfo(row.email)}
                                        />
                                      </Tooltip>
                                      <Switch
                                        checked={!!row.enable}
                                        size="small"
                                        loading={togglingEmail === row.email}
                                        aria-label={t('pages.clients.enabled')}
                                        onChange={(next) => onToggleEnable(row, next)}
                                      />
                                      <Dropdown
                                        trigger={['click']}
                                        placement="bottomRight"
                                        menu={{
                                          items: [
                                            {
                                              key: 'qr',
                                              label: (
                                                <>
                                                  <QrcodeOutlined aria-hidden />{' '}
                                                  {t('pages.clients.qrCode')}
                                                </>
                                              ),
                                              onClick: () => onShowQr(row.email),
                                            },
                                            {
                                              key: 'getIps',
                                              label: (
                                                <>
                                                  <GlobalOutlined aria-hidden />{' '}
                                                  {t('pages.clients.getIps')}
                                                </>
                                              ),
                                              onClick: () => onGetIps(row.email),
                                            },
                                            {
                                              key: 'reset',
                                              label: (
                                                <>
                                                  <RetweetOutlined aria-hidden />{' '}
                                                  {t('pages.inbounds.resetTraffic')}
                                                </>
                                              ),
                                              onClick: () => onResetTraffic(row.email),
                                            },
                                            {
                                              key: 'subLinks',
                                              label: (
                                                <>
                                                  <LinkOutlined aria-hidden />{' '}
                                                  {t('pages.clients.subLinks')}
                                                </>
                                              ),
                                              onClick: () => openSubLinks([row.email]),
                                            },
                                            {
                                              key: 'addTraffic',
                                              label: (
                                                <>
                                                  <PlusCircleOutlined aria-hidden />{' '}
                                                  {t('pages.clients.addTraffic')}
                                                </>
                                              ),
                                              disabled: !((row.totalGB || 0) > 0),
                                              children: [10, 20, 50].map((gb) => ({
                                                key: `m-addTraffic-${gb}`,
                                                label: <span dir="ltr">+{gb} GB</span>,
                                                onClick: () =>
                                                  onQuickAdd(
                                                    row.email,
                                                    0,
                                                    gb * 1024 * 1024 * 1024,
                                                  ),
                                              })),
                                            },
                                            {
                                              key: 'addDays',
                                              label: (
                                                <>
                                                  <CalendarOutlined aria-hidden />{' '}
                                                  {t('pages.clients.addDays')}
                                                </>
                                              ),
                                              disabled: !((row.expiryTime || 0) > 0),
                                              children: [7, 30, 90].map((days) => ({
                                                key: `m-addDays-${days}`,
                                                label: (
                                                  <span dir="ltr">
                                                    +{days} {t('pages.clients.daysUnit')}
                                                  </span>
                                                ),
                                                onClick: () => onQuickAdd(row.email, days, 0),
                                              })),
                                            },
                                            {
                                              key: 'revokeSub',
                                              danger: true,
                                              label: (
                                                <>
                                                  <DisconnectOutlined aria-hidden />{' '}
                                                  {t('pages.clients.revokeSub')}
                                                </>
                                              ),
                                              onClick: () => onRevokeSub(row.email),
                                            },
                                            {
                                              key: 'edit',
                                              label: (
                                                <>
                                                  <EditOutlined aria-hidden /> {t('edit')}
                                                </>
                                              ),
                                              onClick: () => onEdit(row.email),
                                            },
                                            {
                                              key: 'delete',
                                              danger: true,
                                              label: (
                                                <>
                                                  <DeleteOutlined aria-hidden /> {t('delete')}
                                                </>
                                              ),
                                              onClick: () => onDelete(row.email),
                                            },
                                          ],
                                        }}
                                      >
                                        <Button
                                          type="text"
                                          size="small"
                                          className="row-action-trigger"
                                          icon={<MoreOutlined aria-hidden />}
                                          aria-label={t('more')}
                                        />
                                      </Dropdown>
                                    </div>
                                  </div>
                                  <ClientCardComment comment={row.comment} />
                                  <ClientTrafficCell
                                    compact
                                    up={row.traffic?.up}
                                    down={row.traffic?.down}
                                    total={row.totalGB}
                                    enabled={row.enable}
                                    trafficDiff={trafficDiff}
                                  />
                                  {(() => {
                                    const speed = clientSpeed[row.email];
                                    if (!isActiveSpeed(speed)) return null;
                                    return (
                                      <div className="client-card-speed">
                                        <ClientSpeedTag speed={speed} />
                                      </div>
                                    );
                                  })()}
                                </div>
                              );
                            })}
                          </div>
                        </Spin>
                      )}
                    </Card>
                  </Col>
                </Row>
              )}
            </Spin>
          </Layout.Content>
        </Layout>

        <LazyMount when={formOpen}>
          <ClientFormModal
            open={formOpen}
            mode={formMode}
            client={editingClient}
            attachedIds={editingAttachedIds}
            attachedGroupIds={editingGroupIds}
            attachedExternalLinks={editingExternalLinks}
            emergencyQuotaBytes={editingEmergencyQuota}
            tunnelAllowedIPs={editingTunnelAllowedIPs}
            inbounds={inbounds}
            tgBotEnable={tgBotEnable}
            groups={allGroups}
            save={onSave}
            resetTraffic={resetTraffic}
            onOpenChange={setFormOpen}
          />
        </LazyMount>
        <LazyMount when={infoOpen}>
          <ClientInfoModal
            open={infoOpen}
            client={infoClient}
            inboundsById={inboundsById}
            tunnelAllowedIPs={viewingTunnelAllowedIPs}
            isOnline={infoClient ? isOnline(infoClient.email) : false}
            subSettings={subSettings}
            hosts={hosts}
            onOpenChange={setInfoOpen}
          />
        </LazyMount>
        <LazyMount when={qrOpen}>
          <ClientQrModal
            open={qrOpen}
            client={qrClient}
            inboundsById={inboundsById}
            tunnelAllowedIPs={viewingTunnelAllowedIPs}
            subSettings={subSettings}
            hosts={hosts}
            onOpenChange={setQrOpen}
          />
        </LazyMount>
        <LazyMount when={bulkAddOpen}>
          <ClientBulkAddModal
            open={bulkAddOpen}
            inbounds={inbounds}
            groups={allGroups}
            onOpenChange={setBulkAddOpen}
            onSaved={() => setBulkAddOpen(false)}
          />
        </LazyMount>
        <LazyMount when={bulkAdjustOpen}>
          <ClientBulkAdjustModal
            open={bulkAdjustOpen}
            count={selectedRowKeys.length}
            onOpenChange={setBulkAdjustOpen}
            onSubmit={async (addDays, addBytes, flow, limitHwid, adTag, externalLinks) => {
              const msg = await bulkAdjust(
                [...selectedRowKeys],
                addDays,
                addBytes,
                flow,
                limitHwid,
                adTag,
                externalLinks,
              );
              if (msg?.success) {
                setSelectedRowKeys([]);
                return msg.obj ?? { adjusted: 0 };
              }
              return null;
            }}
          />
        </LazyMount>
        <LazyMount when={subLinksOpen}>
          <SubLinksModal
            open={subLinksOpen}
            emails={subLinksScope ?? selectedRowKeys}
            clients={clients}
            subSettings={subSettings}
            onOpenChange={(open) => {
              setSubLinksOpen(open);
              if (!open) setSubLinksScope(null);
            }}
          />
        </LazyMount>
        <LazyMount when={ipsEmail !== null}>
          <ClientIpsDialog
            open={ipsEmail !== null}
            email={ipsEmail}
            onOpenChange={(open) => {
              if (!open) setIpsEmail(null);
            }}
          />
        </LazyMount>
        <LazyMount when={bulkAttachOpen}>
          <BulkAttachInboundsModal
            open={bulkAttachOpen}
            count={selectedRowKeys.length}
            onOpenChange={setBulkAttachOpen}
            onSubmit={async (groupIds) => {
              const msg = await bulkAttach([...selectedRowKeys], groupIds);
              if (msg?.success) {
                setSelectedRowKeys([]);
                return msg.obj ?? { attached: [], skipped: [], errors: [] };
              }
              return null;
            }}
          />
        </LazyMount>
        <LazyMount when={bulkDetachOpen}>
          <BulkDetachInboundsModal
            open={bulkDetachOpen}
            count={selectedRowKeys.length}
            availableGroupIds={[
              ...new Set(
                [...selectedRowKeys].flatMap((email) => {
                  const row = rowsByEmail.current.get(email);
                  return Array.isArray(row?.groupIds) ? row.groupIds : [];
                }),
              ),
            ]}
            onOpenChange={setBulkDetachOpen}
            onSubmit={async (groupIds) => {
              const msg = await bulkDetach([...selectedRowKeys], groupIds);
              if (msg?.success) {
                setSelectedRowKeys([]);
                return msg.obj ?? { detached: [], skipped: [], errors: [] };
              }
              return null;
            }}
          />
        </LazyMount>
        <LazyMount when={filterDrawerOpen}>
          <FilterDrawer
            open={filterDrawerOpen}
            onOpenChange={setFilterDrawerOpen}
            filters={filters}
            onChange={setFilters}
            inbounds={inbounds}
            protocols={protocolOptions}
            groups={groupOptions}
            nodes={nodes}
          />
        </LazyMount>
        <LazyMount when={textOpen}>
          <TextModal
            open={textOpen}
            onClose={() => setTextOpen(false)}
            title={textTitle}
            content={textContent}
            fileName={textFileName}
            json
          />
        </LazyMount>
        <LazyMount when={promptOpen}>
          <PromptModal
            open={promptOpen}
            onClose={() => setPromptOpen(false)}
            title={promptTitle}
            okText={promptOkText}
            initialValue={promptInitial}
            loading={promptLoading}
            json
            onConfirm={onPromptConfirm}
          />
        </LazyMount>
      </Layout>
    </ConfigProvider>
  );
}

function bucketChipLabel(b: string, t: (k: string) => string): string {
  switch (b) {
    case 'active':
      return t('subscription.active');
    case 'expiring':
      return t('depletingSoon');
    case 'depleted':
      return t('depleted');
    case 'deactive':
      return t('disabled');
    case 'online':
      return t('online');
    default:
      return b;
  }
}
