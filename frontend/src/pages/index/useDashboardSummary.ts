import { useQuery } from '@tanstack/react-query';

import { HttpUtil } from '@/utils';

// Dashboard summary data for the Rebecca-style overview rows. The clients
// summary comes from the same ListPaged endpoint the clients page uses — its
// Summary block is computed across the full row set, so one pageSize=1 call
// yields exact bucket counts. Panel-user counts come from the admins list
// (super-admin surface; for other roles the query fails and the card hides).

export interface ClientsSummary {
  total: number;
  active: number;
  onlineCount: number;
  depletedCount: number;
  expiringCount: number;
  deactiveCount: number;
  expiredCount: number;
}

export interface PanelUsersSummary {
  total: number;
  superAdmins: number;
  resellers: number;
  standard: number;
  topResellerName?: string;
  topResellerSpent?: number;
}

interface AdminListRow {
  id: number;
  isSuperAdmin?: boolean;
  isReseller?: boolean;
}

interface ResellerListRow {
  user: { username: string };
  profile: { spentBytes?: number };
}

export function useDashboardSummary(enabled: boolean) {
  const summaryQuery = useQuery({
    queryKey: ['dashboard', 'clients-summary'],
    enabled,
    refetchInterval: 20_000,
    queryFn: async (): Promise<ClientsSummary | null> => {
      const msg = await HttpUtil.get<{ summary?: ClientsSummary }>(
        '/panel/api/clients/list/paged?page=1&pageSize=1',
        undefined,
        { silent: true },
      );
      if (!msg?.success || !msg.obj?.summary) return null;
      return msg.obj.summary;
    },
  });

  const usersQuery = useQuery({
    queryKey: ['dashboard', 'panel-users'],
    enabled,
    refetchInterval: 60_000,
    queryFn: async (): Promise<PanelUsersSummary | null> => {
      const [adminsMsg, resellersMsg] = await Promise.all([
        HttpUtil.get<AdminListRow[]>('/panel/api/admins/list', undefined, { silent: true }),
        HttpUtil.get<ResellerListRow[]>('/panel/api/resellers/list', undefined, {
          silent: true,
        }),
      ]);
      if (!adminsMsg?.success || !Array.isArray(adminsMsg.obj)) return null;
      const list = adminsMsg.obj;
      const out: PanelUsersSummary = {
        total: list.length,
        superAdmins: list.filter((x) => x.isSuperAdmin).length,
        resellers: list.filter((x) => x.isReseller).length,
        standard: list.filter((x) => !x.isSuperAdmin && !x.isReseller).length,
      };
      if (resellersMsg?.success && Array.isArray(resellersMsg.obj) && resellersMsg.obj.length) {
        const top = [...resellersMsg.obj].sort(
          (a, b) => (b.profile?.spentBytes ?? 0) - (a.profile?.spentBytes ?? 0),
        )[0];
        if (top) {
          out.topResellerName = top.user.username;
          out.topResellerSpent = top.profile?.spentBytes ?? 0;
        }
      }
      return out;
    },
  });

  return {
    summary: summaryQuery.data ?? null,
    users: usersQuery.data ?? null,
  };
}
