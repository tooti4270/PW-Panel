import type { ReactNode } from 'react';
import { Card } from 'antd';

// Rebecca-style overview cards (dashboard-next features/overview/cards.tsx),
// rebuilt on antd: KpiCard (label + toned icon, big value, hint), ResourceCard
// (label + percent, value + detail, meter, avg/peak footer) and SectionCard
// (bordered header with icon tile + title + optional action, padded content).

export function meterTone(percent: number): string {
  if (percent >= 90) return 'var(--ant-color-error)';
  if (percent >= 75) return 'var(--ant-color-warning)';
  return 'var(--ant-color-primary)';
}

interface KpiCardProps {
  label: string;
  value: ReactNode;
  hint?: string;
  icon: ReactNode;
  tone?: string;
}

export function KpiCard({ label, value, hint, icon, tone }: KpiCardProps) {
  return (
    <Card className="ov-kpi" styles={{ body: { padding: 14 } }}>
      <div className="ov-kpi-top">
        <span className="ov-kpi-label">{label}</span>
        <span className="ov-kpi-icon" style={tone ? { color: tone } : undefined}>
          {icon}
        </span>
      </div>
      <div className="ov-kpi-value">{value}</div>
      {hint ? <div className="ov-kpi-hint">{hint}</div> : null}
    </Card>
  );
}

interface ResourceCardProps {
  label: string;
  value: ReactNode;
  detail?: string;
  percent: number;
  footerLeft?: ReactNode;
  footerRight?: ReactNode;
}

export function ResourceCard({
  label,
  value,
  detail,
  percent,
  footerLeft,
  footerRight,
}: ResourceCardProps) {
  const tone = meterTone(percent);
  const clamped = Math.max(0, Math.min(100, percent));
  return (
    <Card className="ov-res" styles={{ body: { padding: 14 } }}>
      <div className="ov-res-top">
        <span className="ov-kpi-label">{label}</span>
        <span className="ov-res-pct" style={{ color: tone }}>
          {percent.toFixed(0)}%
        </span>
      </div>
      <div
        className="ov-res-value"
        style={percent >= 75 ? { color: tone } : undefined}
      >
        {value}
        {detail ? <span className="ov-res-detail">{detail}</span> : null}
      </div>
      <div className="ov-meter" role="presentation">
        <span
          className="ov-meter-fill"
          style={{ width: `${clamped}%`, background: tone }}
        />
      </div>
      {footerLeft || footerRight ? (
        <div className="ov-res-foot">
          <span>{footerLeft}</span>
          <span>{footerRight}</span>
        </div>
      ) : null}
    </Card>
  );
}

interface SectionCardProps {
  title: string;
  icon: ReactNode;
  action?: ReactNode;
  children: ReactNode;
  contentClassName?: string;
}

export function SectionCard({ title, icon, action, children, contentClassName }: SectionCardProps) {
  return (
    <Card className="ov-sec" styles={{ body: { padding: 0 } }}>
      <div className="ov-sec-head">
        <span className="ov-sec-title">
          <span className="ov-sec-icon">{icon}</span>
          {title}
        </span>
        {action}
      </div>
      <div className={contentClassName ?? 'ov-sec-body'}>{children}</div>
    </Card>
  );
}
