import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Collapse, InputNumber, Select, Switch, message } from 'antd';
import { useFormContext } from 'react-hook-form';

import { FormField } from '@/components/form/rhf';
import { HttpUtil } from '@/utils';

// §10 inbound extras, rendered at the foot of the Basic tab:
//  - the preset picker (add mode): pre-fills the form from a snapshot,
//    never creates anything by itself; clients are stripped server-side.
//  - traffic weighting: the flat coefficient + the threshold multiplier
//    (composition: coefficient first, then the threshold — see
//    traffic_coefficient.go).
//  - inbound speed-limit defaults (KB/s; per-client overrides win).
//  - "Exit via": the per-inbound outbound binding. In edit mode it is
//    applied immediately through its own endpoint (it edits the Xray
//    template's routing rules, not the inbound row).

interface Preset {
  name: string;
  data: string;
  builtin: boolean;
}

export function PresetPicker() {
  const { t } = useTranslation();
  const { setValue } = useFormContext();
  const [presets, setPresets] = useState<Preset[]>([]);

  useEffect(() => {
    let live = true;
    (async () => {
      const msg = await HttpUtil.get('/panel/api/inbounds/presets', undefined, { silent: true });
      if (live && msg?.success && Array.isArray(msg.obj)) setPresets(msg.obj as Preset[]);
    })();
    return () => {
      live = false;
    };
  }, []);

  const apply = (name: string) => {
    const preset = presets.find((p) => p.name === name);
    if (!preset) return;
    try {
      const snap = JSON.parse(preset.data) as Record<string, unknown>;
      if (typeof snap.protocol === 'string') setValue('protocol', snap.protocol);
      if (snap.settings) setValue('settings', snap.settings);
      if (snap.streamSettings) setValue('streamSettings', snap.streamSettings);
      if (snap.sniffing) setValue('sniffing', snap.sniffing);
      message.success(t('pages.inbounds.extras.presetApplied'));
    } catch {
      message.error(t('pages.inbounds.extras.presetInvalid'));
    }
  };

  if (presets.length === 0) return null;
  return (
    <FormField name="__preset" label={t('pages.inbounds.extras.preset')}>
      <Select
        allowClear
        placeholder={t('pages.inbounds.extras.presetPlaceholder')}
        options={presets.map((p) => ({ value: p.name, label: p.name }))}
        onChange={(v) => v && apply(v)}
      />
    </FormField>
  );
}

export function ExitViaPicker({ inboundId }: { inboundId: number | null }) {
  const { t } = useTranslation();
  const [tags, setTags] = useState<string[]>([]);
  const [current, setCurrent] = useState<string>('');

  useEffect(() => {
    let live = true;
    (async () => {
      const msg = await HttpUtil.get('/panel/api/inbounds/outboundTags', undefined, { silent: true });
      if (live && msg?.success && Array.isArray(msg.obj)) setTags(msg.obj as string[]);
      if (inboundId != null) {
        const b = await HttpUtil.get(`/panel/api/inbounds/${inboundId}/binding`, undefined, {
          silent: true,
        });
        if (live && b?.success) {
          const obj = b.obj as { outboundTag?: string } | undefined;
          setCurrent(obj?.outboundTag ?? '');
        }
      }
    })();
    return () => {
      live = false;
    };
  }, [inboundId]);

  const apply = async (tag: string) => {
    if (inboundId == null) return;
    const msg = await HttpUtil.post(`/panel/api/inbounds/${inboundId}/binding`, {
      outboundTag: tag,
    });
    if (msg?.success) {
      setCurrent(tag);
      message.success(t('pages.inbounds.extras.bindingSaved'));
    } else {
      message.error(msg?.msg || t('somethingWentWrong'));
    }
  };

  return (
    <FormField name="__exitVia" label={t('pages.inbounds.extras.exitVia')} tooltip={t('pages.inbounds.extras.exitViaHelp')}>
      <Select
        allowClear
        disabled={inboundId == null}
        placeholder={t('pages.inbounds.extras.exitViaDefault')}
        value={current || undefined}
        options={tags.map((tag) => ({ value: tag, label: tag }))}
        onChange={(v) => apply(v ?? '')}
      />
    </FormField>
  );
}

export default function InboundExtras({ inboundId }: { inboundId: number | null }) {
  const { t } = useTranslation();
  const k = (name: string) => t(`pages.inbounds.extras.${name}`);
  return (
    <Collapse
      ghost
      items={[
        {
          key: 'extras',
          label: k('title'),
          children: (
            <>
              <FormField name="coefficient" label={k('coefficient')} tooltip={k('coefficientHelp')}>
                <InputNumber min={0.01} max={100} step={0.1} />
              </FormField>
              <FormField
                name="trafficMultiplierEnable"
                valueProp="checked"
                label={k('thresholdEnable')}
              >
                <Switch />
              </FormField>
              <FormField name="trafficMultiplierAfter" label={k('thresholdAfter')}>
                <InputNumber min={0} step={1024 * 1024} />
              </FormField>
              <FormField name="trafficMultiplier" label={k('thresholdMultiplier')}>
                <InputNumber min={0} step={0.5} />
              </FormField>
              <FormField name="speedLimitEnable" valueProp="checked" label={k('speedEnable')}>
                <Switch />
              </FormField>
              <FormField name="speedLimitDown" label={k('speedDown')}>
                <InputNumber min={0} step={128} />
              </FormField>
              <FormField name="speedLimitSeparate" valueProp="checked" label={k('speedSeparate')}>
                <Switch />
              </FormField>
              <FormField name="speedLimitUp" label={k('speedUp')}>
                <InputNumber min={0} step={128} />
              </FormField>
              <FormField name="speedLimitAfter" label={k('speedAfter')}>
                <InputNumber min={0} step={1024 * 1024} />
              </FormField>
              <ExitViaPicker inboundId={inboundId} />
            </>
          ),
        },
      ]}
    />
  );
}
