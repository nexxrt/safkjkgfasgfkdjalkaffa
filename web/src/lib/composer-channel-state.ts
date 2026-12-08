export interface ChannelComposerState {
  draftsByChannel: Record<string, string>;
  quietByChannel: Record<string, boolean>;
}

export const EMPTY_CHANNEL_COMPOSER_STATE: ChannelComposerState = {
  draftsByChannel: {},
  quietByChannel: {},
};

export function getChannelDraft(state: ChannelComposerState, channelId: string): string {
  return state.draftsByChannel[channelId] ?? "";
}

export function setChannelDraft(
  state: ChannelComposerState,
  channelId: string,
  text: string,
): ChannelComposerState {
  if (!channelId) return state;
  if (text === "") {
    if (!(channelId in state.draftsByChannel)) return state;
    const nextDrafts = { ...state.draftsByChannel };
    delete nextDrafts[channelId];
    return { ...state, draftsByChannel: nextDrafts };
  }
  if (state.draftsByChannel[channelId] === text) return state;
  return {
    ...state,
    draftsByChannel: { ...state.draftsByChannel, [channelId]: text },
  };
}

/**
 * Resolves the active quiet-send setting for a channel: explicit per-channel overrides
 * persist across channel switches, while untouched channels inherit `defaultQuiet`.
 */
export function resolveChannelQuiet(
  state: ChannelComposerState,
  channelId: string,
  defaultQuiet: boolean,
): boolean {
  if (channelId && Object.prototype.hasOwnProperty.call(state.quietByChannel, channelId)) {
    return Boolean(state.quietByChannel[channelId]);
  }
  return defaultQuiet;
}

export function setChannelQuiet(
  state: ChannelComposerState,
  channelId: string,
  quiet: boolean,
): ChannelComposerState {
  if (!channelId) return state;
  if (state.quietByChannel[channelId] === quiet) return state;
  return {
    ...state,
    quietByChannel: { ...state.quietByChannel, [channelId]: quiet },
  };
}

/**
 * Determines whether pressing Enter in the composer should send the message (HC-10).
 * Excludes Shift+Enter, IME composition, Enter-to-send=off, and coarse-pointer (touch) devices.
 */
export function shouldSendComposerOnEnter(
  event: { key: string; shiftKey: boolean; isComposing?: boolean },
  enterToSend: boolean,
  isCoarsePointer: boolean,
): boolean {
  if (event.key !== "Enter") return false;
  if (!enterToSend) return false;
  if (event.shiftKey) return false;
  if (event.isComposing) return false;
  if (isCoarsePointer) return false;
  return true;
}
