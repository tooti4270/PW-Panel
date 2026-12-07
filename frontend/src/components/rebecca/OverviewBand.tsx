import type { ReactNode } from 'react';
import { Popover } from 'antd';
import './OverviewBand.css';

export interface BandSegment {
  label: string;
  count: number;
  color: string;
  onClick?: () => void;
  active?: boolean;
  popover?: ReactNode;
}

export interface BandRow {
  dotColor?: string;
  label: string;
  value: ReactNode;
  caption?: string;
  onClick?: () => void;
  active?: boolean;
  popover?: ReactNode;
}

export interface OverviewBandProps {
  total: {
    label: string;
    value: ReactNode;
    caption?: string;
    onClick?: () => void;
    active?: boolean;
  };
  rows?: BandRow[];
  distribution?: { segments: BandSegment[] };
  extra?: { label: string; value: ReactNode; caption?: string };
}

// Rebecca-style overview band (mirrors the Services/Users OverviewBand in
// Rebecca's dashboard): one fused strip with a big total on the left, two
// stat rows, a segmented distribution bar with a legend, and an extra figure
// on the right. Rendered with PW theme tokens.
export default function OverviewBand({ total, rows, distribution, extra }: OverviewBandProps) {
  const segments = (distribution?.segments ?? []).filter((s) => s.count > 0);
  const segTotal = segments.reduce((sum, s) => sum + s.count, 0);
  return (
    <div className="rb-band">
      <div className="rb-band-section rb-band-total">
        <div className="rb-band-label">{total.label}</div>
        {total.onClick ? (
          <button
            type="button"
            className={`rb-band-big rb-band-link${total.active ? ' is-active' : ''}`}
            onClick={total.onClick}
          >
            {total.value}
          </button>
        ) : (
          <div className="rb-band-big">{total.value}</div>
        )}
        {total.caption ? <div className="rb-band-caption">{total.caption}</div> : null}
      </div>

      {rows && rows.length > 0 ? (
        <div className="rb-band-section rb-band-rows">
          {rows.map((row, i) => (
            <div className="rb-band-row" key={i}>
              <span className="rb-band-row-head">
                {row.dotColor ? (
                  <span className="rb-band-dot" style={{ background: row.dotColor }} />
                ) : null}
                <span className="rb-band-row-label">{row.label}</span>
              </span>
              {row.onClick && row.popover ? (
                <Popover content={row.popover} trigger="hover">
                  <button
                    type="button"
                    className={`rb-band-row-value rb-band-link${row.active ? ' is-active' : ''}`}
                    onClick={row.onClick}
                  >
                    {row.value}
                  </button>
                </Popover>
              ) : row.onClick ? (
                <button
                  type="button"
                  className={`rb-band-row-value rb-band-link${row.active ? ' is-active' : ''}`}
                  onClick={row.onClick}
                >
                  {row.value}
                </button>
              ) : row.popover ? (
                <Popover content={row.popover} trigger="click">
                  <button type="button" className="rb-band-row-value rb-band-link">
                    {row.value}
                  </button>
                </Popover>
              ) : (
                <span className="rb-band-row-value">{row.value}</span>
              )}
              {row.caption ? <span className="rb-band-caption">{row.caption}</span> : null}
            </div>
          ))}
        </div>
      ) : null}

      {distribution ? (
        <div className="rb-band-section rb-band-dist">
          {segTotal > 0 ? (
            <>
              <div className="rb-band-bar" role="presentation">
                {segments.map((s) => (
                  <span
                    key={s.label}
                    className="rb-band-bar-seg"
                    style={{
                      background: s.color,
                      flexGrow: s.count,
                      flexBasis: 0,
                    }}
                    title={`${s.label}: ${s.count}`}
                  />
                ))}
              </div>
              <div className="rb-band-legend">
                {segments.map((s) => {
                  const body = (
                    <>
                      <span className="rb-band-dot" style={{ background: s.color }} />
                      <span className="rb-band-legend-label">{s.label}</span>
                      <span className="rb-band-legend-count">{s.count}</span>
                    </>
                  );
                  return s.onClick && s.popover ? (
                    <Popover key={s.label} content={s.popover} trigger="hover">
                      <button
                        type="button"
                        className={`rb-band-legend-item rb-band-link${s.active ? ' is-active' : ''}`}
                        onClick={s.onClick}
                      >
                        {body}
                      </button>
                    </Popover>
                  ) : s.onClick ? (
                    <button
                      type="button"
                      key={s.label}
                      className={`rb-band-legend-item rb-band-link${s.active ? ' is-active' : ''}`}
                      onClick={s.onClick}
                    >
                      {body}
                    </button>
                  ) : s.popover ? (
                    <Popover key={s.label} content={s.popover} trigger="click">
                      <button type="button" className="rb-band-legend-item rb-band-link">
                        {body}
                      </button>
                    </Popover>
                  ) : (
                    <span key={s.label} className="rb-band-legend-item">
                      {body}
                    </span>
                  );
                })}
              </div>
            </>
          ) : (
            <div className="rb-band-caption">—</div>
          )}
        </div>
      ) : null}

      {extra ? (
        <div className="rb-band-section rb-band-extra">
          <div className="rb-band-label">{extra.label}</div>
          <div className="rb-band-big">{extra.value}</div>
          {extra.caption ? <div className="rb-band-caption">{extra.caption}</div> : null}
        </div>
      ) : null}
    </div>
  );
}
