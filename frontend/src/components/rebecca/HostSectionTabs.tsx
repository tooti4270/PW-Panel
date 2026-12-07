import { useNavigate } from 'react-router';
import { useTranslation } from 'react-i18next';
import { AppstoreOutlined, LinkOutlined } from '@ant-design/icons';
import './HostSectionTabs.css';

// Rebecca's Host-settings section is a single page with two tabs — Inbounds
// and Hosts (HostsPage in Rebecca's dashboard). PW keeps its two routes; this
// strip reproduces the same tab arrangement at the top of both pages so the
// section reads as one Rebecca-style section.
export default function HostSectionTabs({ active }: { active: 'inbounds' | 'hosts' }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const tabs = [
    { key: 'inbounds' as const, icon: <LinkOutlined aria-hidden />, label: t('menu.inbounds'), path: '/inbounds' },
    { key: 'hosts' as const, icon: <AppstoreOutlined aria-hidden />, label: t('menu.hosts'), path: '/hosts' },
  ];
  return (
    <div className="rb-section-tabs" role="tablist">
      {tabs.map((tab) => (
        <button
          key={tab.key}
          role="tab"
          aria-selected={active === tab.key}
          className={`rb-section-tab${active === tab.key ? ' is-active' : ''}`}
          onClick={() => {
            if (active !== tab.key) navigate(tab.path);
          }}
        >
          {tab.icon}
          <span>{tab.label}</span>
        </button>
      ))}
    </div>
  );
}
