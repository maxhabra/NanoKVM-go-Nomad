import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Spin } from 'antd';
import clsx from 'clsx';
import { useAtom, useAtomValue, useSetAtom } from 'jotai';
import { useTranslation } from 'react-i18next';

import * as api from '@/api/stream.ts';
import { VideoStatus } from '@/types';
import { maintainConnection } from '@/lib/connection-recovery.ts';
import {
  remoteScreenAspectRatioAtom,
  videoParametersAtom,
  videoReconnectingAtom,
  videoStatusAtom,
  videoVolumeAtom,
  webrtcConnectionFailedAtom
} from '@/jotai/screen.ts';

import { useMicrophone } from '../microphone-context.tsx';
import {
  attachAudioStream,
  disposeAudioVolumeSynchronization,
  resolveVolumeAfterAutoplayBlock,
  synchronizeAudioVolume
} from './audio-volume.ts';
import { ScreenViewport } from './screen-viewport.tsx';
import {
  usePortalDetectionFromElement,
  useScreenLayout,
  useScreenSourceSize
} from './use-screen-layout.ts';
import { openWebrtcSession } from './webrtc-session.ts';

export const Webrtc = ({ codec }: { codec: 'h264' | 'h265' }) => {
  const setReconnecting = useSetAtom(videoReconnectingAtom);
  const { t } = useTranslation();
  const videoParameters = useAtomValue(videoParametersAtom);
  const setVideoStatus = useSetAtom(videoStatusAtom);
  const setWebrtcConnectionFailed = useSetAtom(webrtcConnectionFailedAtom);
  const setRemoteScreenAspectRatio = useSetAtom(remoteScreenAspectRatioAtom);
  const [volume, setVolume] = useAtom(videoVolumeAtom);
  const { registerAudioTransport } = useMicrophone();
  const { cropReady, viewportStyle, wrapperStyle, screenScale, mediaStyle } = useScreenLayout(
    videoParameters.scale
  );

  const [isPlaying, setIsPlaying] = useState(true);
  const [isLoading, setIsLoading] = useState(true);

  const videoRef = useRef<HTMLVideoElement | null>(null);
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const volumeRef = useRef(volume);

  usePortalDetectionFromElement(videoRef);
  useScreenSourceSize(videoRef);

  function updateRemoteScreenAspectRatio() {
    const video = videoRef.current;
    if (!video?.videoWidth || !video.videoHeight) return;
    setRemoteScreenAspectRatio(video.videoWidth / video.videoHeight);
  }

  useEffect(() => {
    setVideoStatus(VideoStatus.Normal);
    setWebrtcConnectionFailed(false);

    const audioElement = audioRef.current;
    const videoElement = videoRef.current;
    // Keep the initial slow-start hint, but let a late answer succeed until
    // the connection watchdog actually retires this attempt.
    const loadingTimer = setTimeout(() => {
      setWebrtcConnectionFailed(true);
      setIsLoading(false);
    }, 10000);

    let paused = false;
    const stop = maintainConnection(
      codec,
      (attempt) => {
        const { signal } = attempt;
        signal.addEventListener('abort', () => {
          disposeAudioVolumeSynchronization(audioElement);
          if (videoElement) videoElement.srcObject = null;
          if (audioElement) audioElement.srcObject = null;
        });
        const resume = attempt.resuming ? (paused ? 'paused' : '1') : '';
        openWebrtcSession(attempt, {
          socket: codec === 'h264' ? api.webrtcH264(resume) : api.webrtcH265(resume),
          registerAudioTransport,
          connected() {
            clearTimeout(loadingTimer);
            setWebrtcConnectionFailed(false);
            setIsLoading(false);
          },
          status(update) {
            paused = update.status === VideoStatus.InconsistentVideoMode;
            setVideoStatus(update.status);
            setIsPlaying(update.isPlaying);
            setIsLoading(false);
          },
          track(track) {
            const stream = new MediaStream([track]);
            if (track.kind === 'video') {
              if (videoElement) videoElement.srcObject = stream;
              return;
            }
            const attemptedVolume = volumeRef.current;
            void attachAudioStream(audioElement, stream, attemptedVolume).then((result) => {
              if (signal.aborted || result !== 'blocked') return;
              setVolume((currentVolume) => {
                const nextVolume = resolveVolumeAfterAutoplayBlock(currentVolume, attemptedVolume);
                volumeRef.current = nextVolume;
                return nextVolume;
              });
            });
          }
        });
      },
      (retrying) => {
        setReconnecting(retrying);
        if (retrying) {
          clearTimeout(loadingTimer);
          setWebrtcConnectionFailed(true);
          setIsLoading(false);
        }
      }
    );
    return () => {
      stop();
      clearTimeout(loadingTimer);
      setVideoStatus(VideoStatus.Normal);
      setWebrtcConnectionFailed(false);
    };
  }, [
    codec,
    registerAudioTransport,
    setVideoStatus,
    setVolume,
    setWebrtcConnectionFailed,
    setReconnecting
  ]);

  useLayoutEffect(() => {
    let active = true;
    const attemptedVolume = volume;
    volumeRef.current = volume;
    void synchronizeAudioVolume(audioRef.current, attemptedVolume).then((result) => {
      if (!active || result !== 'blocked') return;

      setVolume((currentVolume) => {
        const nextVolume = resolveVolumeAfterAutoplayBlock(currentVolume, attemptedVolume);
        volumeRef.current = nextVolume;
        return nextVolume;
      });
    });

    return () => {
      active = false;
    };
  }, [setVolume, volume]);

  return (
    <Spin
      size="large"
      tip={t('screen.loading')}
      spinning={isLoading}
      wrapperClassName="nanokvm-screen-loading"
    >
      <ScreenViewport contentStyle={viewportStyle} screenScale={screenScale}>
        <div
          className={cropReady ? 'relative' : 'relative h-full w-full'}
          style={wrapperStyle}
          data-input-region-host="screen"
        >
          <video
            id="screen"
            ref={videoRef}
            className={clsx(
              cropReady ? 'block select-none' : 'block h-full w-full select-none object-contain',
              isPlaying ? 'opacity-100' : 'opacity-0'
            )}
            style={mediaStyle}
            muted
            autoPlay
            playsInline
            controls={false}
            onLoadedMetadata={updateRemoteScreenAspectRatio}
            onPlaying={() => {
              setIsLoading(false);
              updateRemoteScreenAspectRatio();
            }}
            onResize={updateRemoteScreenAspectRatio}
            onClick={(e) => {
              e.stopPropagation();
              e.preventDefault();
            }}
          />
        </div>

        <audio ref={audioRef} muted autoPlay playsInline />
      </ScreenViewport>
    </Spin>
  );
};
