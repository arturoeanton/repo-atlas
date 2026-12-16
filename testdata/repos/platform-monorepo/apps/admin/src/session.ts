import { decodeSession } from "@acme/auth/src/internal/session";

export function readSession() {
  return decodeSession(document.cookie);
}
