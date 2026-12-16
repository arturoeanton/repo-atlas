export function decodeSession(cookie: string): string | null {
  const m = cookie.match(/sid=([^;]+)/);
  return m ? m[1] : null;
}
