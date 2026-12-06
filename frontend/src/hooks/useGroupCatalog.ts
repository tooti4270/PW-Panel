import { useEffect, useState } from 'react';

import { HttpUtil } from '@/utils';

export interface GroupCatalogEntry {
  id: number;
  name: string;
  inboundIds: number[];
}

// useGroupCatalog loads the inbound-group catalog (group → its inbound
// ids) for group pickers. Super admins get the full list; other callers
// fall back to the alias picker, which carries the same mapping for the
// groups assigned to them. Loads when `active` flips true; null while
// loading or inactive.
export function useGroupCatalog(active: boolean): GroupCatalogEntry[] | null {
  const [catalog, setCatalog] = useState<GroupCatalogEntry[] | null>(null);

  useEffect(() => {
    if (!active) return;
    let cancelled = false;
    (async () => {
      type GroupViewLite = {
        group: { id: number; name: string };
        inbounds: { inboundId: number }[];
      };
      const listMsg = await HttpUtil.get<GroupViewLite[]>('/panel/api/groups/list', undefined, {
        silent: true,
      });
      if (!cancelled && listMsg?.success && Array.isArray(listMsg.obj)) {
        setCatalog(
          listMsg.obj.map((v) => ({
            id: v.group.id,
            name: v.group.name,
            inboundIds: (v.inbounds || []).map((i) => i.inboundId),
          })),
        );
        return;
      }
      type PickerLite = { groupId: number; groupName: string; inboundId: number };
      const pk = await HttpUtil.get<PickerLite[]>('/panel/api/groups/picker', undefined, {
        silent: true,
      });
      if (cancelled) return;
      if (pk?.success && Array.isArray(pk.obj)) {
        const byGroup = new Map<number, GroupCatalogEntry>();
        for (const e of pk.obj) {
          const g = byGroup.get(e.groupId) || {
            id: e.groupId,
            name: e.groupName,
            inboundIds: [],
          };
          g.inboundIds.push(e.inboundId);
          byGroup.set(e.groupId, g);
        }
        setCatalog([...byGroup.values()]);
      } else {
        setCatalog([]);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [active]);

  return catalog;
}

export function groupSelectOptions(catalog: GroupCatalogEntry[] | null) {
  return (catalog || []).map((g) => ({
    label: `${g.name} (${g.inboundIds.length})`,
    value: g.id,
    title: g.name,
  }));
}
