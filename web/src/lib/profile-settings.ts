export interface AccountProfileFields {
  displayName: string;
  bio: string;
  avatarColor: string;
  avatarUrl: string;
  statusText: string;
  statusColor: string;
}

export interface ServerMemberProfileSource {
  user_id: string;
  username: string;
  display_name?: string;
  bio?: string;
  avatar_color?: string;
  avatar_url?: string;
  status_text?: string;
  status_color?: string;
}

export const PROFILE_SETTING_KEYS = [
  "displayName",
  "bio",
  "avatarColor",
  "avatarUrl",
  "statusText",
  "statusColor",
] as const;

export const DEFAULT_PROFILE_FIELDS: AccountProfileFields = {
  displayName: "",
  bio: "Пользователь HyperCord",
  avatarColor: "#5865F2",
  avatarUrl: "",
  statusText: "",
  statusColor: "#5865F2",
};

/**
 * Remove per-account profile attributes before persisting device/app preferences
 * into shared `hc_client_settings` so signing into another account never inherits
 * the previous account's display name, bio, avatar, or status.
 */
export function stripProfileSettings<T extends Record<string, unknown>>(
  settings: T,
): Omit<T, (typeof PROFILE_SETTING_KEYS)[number]> {
  const copy: Record<string, unknown> = { ...settings };
  for (const key of PROFILE_SETTING_KEYS) {
    delete copy[key];
  }
  return copy as Omit<T, (typeof PROFILE_SETTING_KEYS)[number]>;
}

/**
 * Derive clean profile fields for the currently authenticated user from the server's
 * member record, falling back to neutral defaults when fields are absent.
 */
export function extractProfileFromMember(
  member: ServerMemberProfileSource | undefined,
  defaults: AccountProfileFields = DEFAULT_PROFILE_FIELDS,
): AccountProfileFields {
  if (!member) {
    return { ...defaults };
  }
  return {
    displayName: member.display_name ?? "",
    bio: member.bio && member.bio.length > 0 ? member.bio : defaults.bio,
    avatarColor:
      member.avatar_color && member.avatar_color.length > 0
        ? member.avatar_color
        : defaults.avatarColor,
    avatarUrl: member.avatar_url ?? "",
    statusText: member.status_text ?? "",
    statusColor:
      member.status_color && member.status_color.length > 0
        ? member.status_color
        : defaults.statusColor,
  };
}
