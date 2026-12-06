import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Card, ConfigProvider, Layout, Typography } from 'antd';
import { BookOutlined } from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';

// §10 Guide page: the fork guide.html's plain-language explanations as
// a React page. The copy is i18n content (pages.guide.*) — fa + en are
// fully written; other locales fall back to English. No external docs
// link: the panel explains itself, in its own words.
const SECTIONS: { heading: string; items: string[] }[] = [
  { heading: 'hBalance', items: ['i13', 'i5', 'i19', 'i11', 'i12'] },
  { heading: 'hCaps', items: ['i1', 'i2', 'i3', 'i4', 'i17', 'i10'] },
  { heading: 'hSales', items: ['i9', 'i18', 'i7', 'i8'] },
  { heading: 'hSub', items: ['i16'] },
  { heading: 'hBot', items: ['i14', 'i15'] },
  { heading: 'hReports', items: ['i6', 'i20'] },
  { heading: 'hCore', items: ['i21', 'i22', 'i23'] },
];

export default function GuidePage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();

  const pageClass = useMemo(() => {
    const classes = ['guide-page'];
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
            <div style={{ maxWidth: 900, margin: '0 auto', padding: 16 }}>
              <Card style={{ marginBottom: 16 }}>
                <Typography.Title level={4} style={{ marginTop: 0 }}>
                  <BookOutlined aria-hidden /> {t('pages.guide.title')}
                </Typography.Title>
                <Typography.Paragraph style={{ marginBottom: 0 }}>
                  {t('pages.guide.intro')}
                </Typography.Paragraph>
              </Card>
              {SECTIONS.map((section) => (
                <Card
                  key={section.heading}
                  title={t(`pages.guide.${section.heading}`)}
                  style={{ marginBottom: 16 }}
                >
                  {section.items.map((item, idx) => (
                    <div key={item}>
                      <Typography.Title level={5}>{t(`pages.guide.${item}Title`)}</Typography.Title>
                      <Typography.Paragraph
                        style={idx === section.items.length - 1 ? { marginBottom: 0 } : undefined}
                      >
                        {t(`pages.guide.${item}Body`)}
                      </Typography.Paragraph>
                    </div>
                  ))}
                </Card>
              ))}
            </div>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
