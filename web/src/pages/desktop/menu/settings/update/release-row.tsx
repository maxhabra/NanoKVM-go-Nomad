import type { ReactNode } from 'react';
import { Tag } from 'antd';
import { useTranslation } from 'react-i18next';

type ReleaseRowProps = {
  name: string;
  latest?: string;
  firmware?: string;
  available?: boolean;
  checking: boolean;
  children?: ReactNode;
};

export const ReleaseRow = ({
  name,
  latest,
  firmware,
  available,
  checking,
  children
}: ReleaseRowProps) => {
  const { t } = useTranslation();
  const status = checking
    ? 'checking'
    : !latest
      ? 'unavailable'
      : available
        ? 'available'
        : 'current';

  return (
    <div className="flex flex-wrap items-center justify-between gap-2 py-3">
      <div className="min-w-0 space-y-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{name}</span>
          <span role="status">
            <Tag color={available ? 'blue' : status === 'unavailable' ? 'orange' : undefined}>
              {t(`settings.update.release.${status}`)}
            </Tag>
          </span>
        </div>
        {latest && (
          <div className="text-xs text-neutral-400">
            {t('settings.update.release.latest')} {latest}
            {firmware && (
              <>
                {' '}
                · {t('settings.update.release.compatible')} {firmware}
              </>
            )}
          </div>
        )}
      </div>
      {children}
    </div>
  );
};
