import semver from 'semver';

import * as api from '@/api/application.ts';
import { installedNomad } from '@/lib/branding.ts';
import { isNewerNomad, isNewerVersion, normalizeVersion } from '@/lib/version.ts';

export async function checkOnlineRelease() {
  try {
    const { code, data } = await api.getVersion();
    if (code !== 0) return null;
    const current = normalizeVersion(data.current);
    const latest = normalizeVersion(data.latest);
    if (!semver.valid(current) || !semver.valid(latest)) return null;
    return {
      current,
      latest,
      firmware: data.firmware,
      available: isNewerVersion(latest, current)
    };
  } catch {
    return null;
  }
}

export async function checkNomadRelease() {
  try {
    const { code, data } = await api.getNomadRelease();
    if (
      code !== 0 ||
      !data ||
      !semver.valid(data.version) ||
      !/^\d+\.\d+\.\d+$/.test(data.version) ||
      !Number.isSafeInteger(data.build) ||
      data.build < 1
    ) {
      return null;
    }
    return { ...data, available: isNewerNomad(data, installedNomad) };
  } catch {
    return null;
  }
}
