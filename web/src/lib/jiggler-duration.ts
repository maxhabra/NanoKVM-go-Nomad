// Preserve the previous maximum and interpret unitless numbers as whole hours.
export const maxJigglerSeconds = 2_147_483_647 * 3600;

export function parseJigglerDuration(input: string): number | null {
  const value = input.trim();
  if (!value) return null;

  let seconds: number;
  if (/^\d+$/.test(value)) {
    seconds = Number(value) * 3600;
  } else {
    const parts =
      /^(\d+):([0-5]\d):([0-5]\d)$/.exec(value) ??
      /^(?:(\d+)h\s*)?(?:(\d+)m\s*)?(?:(\d+)s)?$/i.exec(value);
    if (!parts) return null;
    seconds = Number(parts[1] ?? 0) * 3600 + Number(parts[2] ?? 0) * 60 + Number(parts[3] ?? 0);
  }
  return seconds <= maxJigglerSeconds ? seconds : null;
}

export function formatJigglerDuration(seconds: number): string {
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map((n) => String(n).padStart(2, '0'))
    .join(':');
}
