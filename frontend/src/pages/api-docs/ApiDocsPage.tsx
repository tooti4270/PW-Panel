import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { ConfigProvider, Layout, Tabs } from 'antd';
import SwaggerUI from 'swagger-ui-react';
import 'swagger-ui-react/swagger-ui.css';

import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import './ApiDocsPage.css';

const basePath = window.X_UI_BASE_PATH || '';
const openApiUrl = `${basePath}panel/api/openapi.json`;

interface TaggedOperations {
  keySeq: () => { first: () => string | undefined };
  filter: (keep: (operations: unknown, tag: string) => boolean) => TaggedOperations;
}

interface LayoutSelectors {
  currentFilter: () => string | false;
}

interface SectionTabsProps {
  specSelectors: { tags: () => { toJS: () => { name: string }[] } };
  layoutSelectors: LayoutSelectors;
  layoutActions: { updateFilter: (tag: string) => void };
}

function SectionTabs({ specSelectors, layoutSelectors, layoutActions }: SectionTabsProps) {
  const tags = specSelectors
    .tags()
    .toJS()
    .map((tag) => tag.name);
  return (
    <div className="wrapper section-tabs">
      <Tabs
        size="small"
        activeKey={layoutSelectors.currentFilter() || tags[0]}
        onChange={layoutActions.updateFilter}
        items={tags.map((tag) => ({ key: tag, label: tag }))}
      />
    </div>
  );
}

// Shows one tag at a time, the first until a tab is picked. Swagger's own filter is a
// substring match ("Settings" would also show "Xray Settings") and no-op while unset.
const sectionTabsPlugin = {
  statePlugins: {
    spec: {
      wrapSelectors: {
        taggedOperations:
          (
            select: (...args: unknown[]) => TaggedOperations,
            system: { getSystem: () => { layoutSelectors: LayoutSelectors } },
          ) =>
          (...args: unknown[]) => {
            const operations = select(...args);
            const active =
              system.getSystem().layoutSelectors.currentFilter() || operations.keySeq().first();
            return operations.filter((_, tag) => tag === active);
          },
      },
    },
  },
  components: { FilterContainer: SectionTabs },
};

export default function ApiDocsPage() {
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { t } = useTranslation();

  const pageClass = useMemo(() => {
    const classes = ['api-docs-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  return (
    <ConfigProvider theme={antdThemeConfig}>
      <Layout className={pageClass}>
        <AppSidebar />

        <Layout className="content-shell">
          <Layout.Content className="content-area">
            <div className="docs-wrapper" role="region" aria-label={t('menu.apiDocs')}>
              <SwaggerUI
                url={openApiUrl}
                docExpansion="list"
                deepLinking={false}
                plugins={[sectionTabsPlugin]}
                tryItOutEnabled
                persistAuthorization
              />
            </div>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
