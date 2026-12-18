import type {
  Appearance,
  Bootstrap,
  Profile,
  UpdateProfileRequest,
  UpdateProfileResponse,
  LoginRequest,
  SessionResponse
} from './types';
import {
  parseSessionResponse
} from './schemas';
import { persistStoredSession, clearStoredSession, hasStoredSession, requestJson, requestNoContent } from './http';

export function getProfile(): Promise<Profile> {
  return requestJson<Profile>('/me', { withAuth: true });
}

/** Updates the profile; after a password change, keeps this tab signed in with the new session. */
export async function updateProfile(payload: UpdateProfileRequest): Promise<Profile> {
  const response = await requestJson<UpdateProfileResponse>('/me', {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (response.session) {
    persistStoredSession(response.session);
  }
  return response.profile;
}

/**
 * Fetches the setup state, the appearance, and (with a stored session) the profile in one
 * request. A stale session is refused with a 401, which clears it like any other request.
 */
export function getBootstrap(): Promise<Bootstrap> {
  return requestJson<Bootstrap>('/bootstrap', { withAuth: hasStoredSession() });
}

/** The presentation settings, such as the interface font; available without signing in. */
export function getAppearance(): Promise<Appearance> {
  return requestJson<Appearance>('/appearance');
}

export function createSession(payload: LoginRequest): Promise<SessionResponse> {
  return requestJson<unknown>('/session', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json'
    },
    body: JSON.stringify(payload)
  }).then(parseSessionResponse);
}

export async function logoutSession(): Promise<void> {
  try {
    await requestNoContent('/session', { method: 'DELETE', withAuth: true });
  } finally {
    clearStoredSession();
  }
}
