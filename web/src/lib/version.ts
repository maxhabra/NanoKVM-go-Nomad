import semver from 'semver';

export function normalizeVersion(version: string) {
  return version.trim().replace(/^[vV]/, '');
}

export function isNewerVersion(latest: string, current: string) {
  const normalizedLatest = normalizeVersion(latest);
  const normalizedCurrent = normalizeVersion(current);

  if (!semver.valid(normalizedLatest) || !semver.valid(normalizedCurrent)) {
    return false;
  }

  return semver.gt(normalizedLatest, normalizedCurrent);
}

export type NomadRelease = { version: string; build: number; firmware?: string };

export function isNewerNomad(latest: NomadRelease, installed: NomadRelease) {
  return latest.version === installed.version
    ? latest.build > installed.build
    : isNewerVersion(latest.version, installed.version);
}
