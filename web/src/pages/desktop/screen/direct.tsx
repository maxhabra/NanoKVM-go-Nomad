import { useEffect, useRef } from 'react';
import { useAtomValue, useSetAtom } from 'jotai';

import * as api from '@/api/stream.ts';
import { VideoStatus } from '@/types';
import { maintainConnection } from '@/lib/connection-recovery.ts';
import { initialScreenCropState } from '@/lib/screen-crop.ts';
import {
  detectedScreenAreaAtom,
  portalDetectionPhaseAtom,
  portalModeAtom,
  remoteScreenAspectRatioAtom,
  screenSourceSizeAtom,
  videoParametersAtom,
  videoReconnectingAtom,
  videoStatusAtom
} from '@/jotai/screen.ts';

import DirectWorker from './direct.worker.ts?worker';
import { ScreenViewport } from './screen-viewport.tsx';
import { useScreenLayout } from './use-screen-layout.ts';
import { parseStreamEvent, parseVideoStatusUpdate } from './video-status.ts';

export const Direct = ({ codec }: { codec: 'h264' | 'h265' }) => {
  const setReconnecting = useSetAtom(videoReconnectingAtom);
  const videoParameters = useAtomValue(videoParametersAtom);
  const portalMode = useAtomValue(portalModeAtom);
  const currentVideoStatus = useAtomValue(videoStatusAtom);
  const setRemoteScreenAspectRatio = useSetAtom(remoteScreenAspectRatioAtom);
  const setDetectedArea = useSetAtom(detectedScreenAreaAtom);
  const setDetectionPhase = useSetAtom(portalDetectionPhaseAtom);
  const setSourceSize = useSetAtom(screenSourceSizeAtom);
  const setVideoStatus = useSetAtom(videoStatusAtom);
  const { cropReady, viewportStyle, wrapperStyle, screenScale, mediaStyle } = useScreenLayout(
    videoParameters.scale
  );

  const canvasRef = useRef<HTMLCanvasElement>(null);
  const workerRef = useRef<Worker | null>(null);
  const portalDetectionEnabledRef = useRef(
    portalMode === 'auto' && currentVideoStatus === VideoStatus.Normal
  );

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) {
      return;
    }

    setVideoStatus(VideoStatus.Normal);

    const worker = new DirectWorker();
    workerRef.current = worker;
    let generation = 0;
    let drawn: (() => void) | undefined;
    worker.onmessage = (event: MessageEvent) => {
      if (event.data?.type === 'first_frame' && event.data.generation === generation) drawn?.();
      if (event.data?.type === 'screen_size_changed' && event.data.aspectRatio) {
        canvas.dataset.mediaWidth = String(event.data.width);
        canvas.dataset.mediaHeight = String(event.data.height);
        setRemoteScreenAspectRatio(Number(event.data.aspectRatio));
        setSourceSize({ width: Number(event.data.width), height: Number(event.data.height) });
      }
      if (
        portalDetectionEnabledRef.current &&
        event.data?.type === 'portal_effective_area' &&
        event.data.area
      ) {
        setDetectedArea(event.data.area);
        setDetectionPhase(event.data.phase ?? 'idle');
      }
    };

    const offscreen = canvas.transferControlToOffscreen();
    worker.postMessage(
      {
        type: codec === 'h264' ? 'init_h264' : 'init_h265',
        canvas: offscreen,
        enabled: portalDetectionEnabledRef.current
      },
      [offscreen]
    );

    let paused = false;
    const stop = maintainConnection(
      codec === 'h264' ? 'h264-direct' : 'h265-direct',
      (attempt) => {
        const resume = attempt.resuming ? (paused ? 'paused' : '1') : '';
        const ws = codec === 'h264' ? api.directH264(resume) : api.directH265(resume);
        ws.binaryType = 'arraybuffer';
        worker.postMessage({ type: 'begin', generation: ++generation });
        let hasFrame = false;
        let expectsVideo = true;
        drawn = () => {
          hasFrame = true;
          attempt.ready();
        };
        attempt.signal.addEventListener('abort', () => {
          drawn = undefined;
          worker.postMessage({ type: 'close' });
          ws.close();
        });
        ws.onclose = attempt.closed;
        ws.onopen = () => attempt.heartbeat(() => ws.send('heartbeat'));
        ws.onmessage = ({ data }) => {
          if (attempt.signal.aborted) return;
          if (typeof data === 'string') {
            if (data === 'heartbeat') return attempt.acknowledge();
            const event = parseStreamEvent(data);
            const update = event && parseVideoStatusUpdate(event);
            if (!update) return;
            paused = update.status === VideoStatus.InconsistentVideoMode;
            setVideoStatus(update.status);
            // Allow wake input while HDMI sleeps. On wake, wait for this
            // connection's first frame without restarting the timer on repeats.
            if (!update.isPlaying) attempt.ready();
            else if (!expectsVideo && !hasFrame) attempt.waitForVideo();
            expectsVideo = update.isPlaying;
          } else if (data instanceof ArrayBuffer) {
            worker.postMessage({ type: 'ws_message', data }, [data]);
          }
        };
      },
      setReconnecting
    );
    return () => {
      stop();
      worker.terminate();
      setDetectedArea(initialScreenCropState);
      setDetectionPhase('idle');
      setSourceSize({ width: 0, height: 0 });
      delete canvas.dataset.mediaWidth;
      delete canvas.dataset.mediaHeight;
      setVideoStatus(VideoStatus.Normal);
    };
  }, [
    codec,
    setReconnecting,
    setDetectedArea,
    setDetectionPhase,
    setRemoteScreenAspectRatio,
    setSourceSize,
    setVideoStatus
  ]);

  useEffect(() => {
    const enabled = portalMode === 'auto' && currentVideoStatus === VideoStatus.Normal;
    portalDetectionEnabledRef.current = enabled;
    workerRef.current?.postMessage({ type: 'set_portal_detection', enabled });

    if (!enabled) {
      setDetectedArea(initialScreenCropState);
      setDetectionPhase('idle');
    }
  }, [currentVideoStatus, portalMode, setDetectedArea, setDetectionPhase]);

  return (
    <ScreenViewport contentStyle={viewportStyle} screenScale={screenScale}>
      <div
        className={cropReady ? 'relative' : 'relative h-full w-full'}
        style={wrapperStyle}
        data-input-region-host="screen"
      >
        <canvas
          id="screen"
          ref={canvasRef}
          className={
            cropReady ? 'block select-none' : 'block h-full w-full select-none object-contain'
          }
          style={mediaStyle}
        ></canvas>
      </div>
    </ScreenViewport>
  );
};
