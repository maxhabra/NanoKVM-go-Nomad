import { lazy, Suspense, type ComponentType, type LazyExoticComponent } from 'react';
import { Flex, Result } from 'antd';
import { useAtomValue } from 'jotai';
import { useTranslation } from 'react-i18next';

import { isMockedDevelopment } from '@/lib/runtime-mode.ts';
import { isWebrtcMode, isWebrtcSupported } from '@/lib/video.ts';
import { videoModeAtom } from '@/jotai/screen.ts';

import { Direct } from './direct.tsx';
import { NoSignalScreen } from './no-signal-screen.tsx';
import { Webrtc } from './webrtc.tsx';

let mockedScreen: LazyExoticComponent<ComponentType> | undefined;

function getMockedScreen() {
  if (!mockedScreen) {
    mockedScreen = lazy(() =>
      import('@/mocks/mock-screen.tsx').then((module) => ({ default: module.MockScreen }))
    );
  }
  return mockedScreen;
}

export const Screen = () => {
  const { t } = useTranslation();
  const videoMode = useAtomValue(videoModeAtom);
  const webrtcSupported = isWebrtcSupported();

  let activeScreen;

  if (import.meta.env.DEV && isMockedDevelopment(import.meta.env.MODE, import.meta.env.DEV)) {
    const MockedScreen = getMockedScreen();
    activeScreen = (
      <Suspense fallback={null}>
        <MockedScreen />
      </Suspense>
    );
  } else if (videoMode === 'h265-direct') {
    activeScreen = <Direct key="h265" codec="h265" />;
  } else if (videoMode === 'h264-direct') {
    activeScreen = <Direct key="h264" codec="h264" />;
  } else if (isWebrtcMode(videoMode) && !webrtcSupported) {
    activeScreen = (
      <Flex className="h-screen w-screen" align="center" justify="center" role="alert">
        <Result
          status="warning"
          title={t('screen.webrtcUnavailable.title')}
          subTitle={t('screen.webrtcUnavailable.description')}
        />
      </Flex>
    );
  } else if (videoMode === 'h265-webrtc') {
    activeScreen = <Webrtc key="h265" codec="h265" />;
  } else {
    activeScreen = <Webrtc key="h264" codec="h264" />;
  }

  return (
    <>
      {activeScreen}
      <NoSignalScreen />
    </>
  );
};
