export interface UserPermissions {
  can_create_channels: boolean;
  can_delete_any_messages: boolean;
  can_edit_own_messages: boolean;
  can_delete_own_messages: boolean;
  can_pin_messages: boolean;
  can_upload_files: boolean;
  can_manage_kanban: boolean;
  can_use_whiteboard: boolean;
  can_use_voice: boolean;
  can_use_p2p_calls: boolean;
  can_trigger_fx: boolean;
  can_use_shared_media: boolean;
  can_install_client_plugins: boolean;
}

export interface Member {
  user_id: string;
  username: string;
  display_name?: string;
  bio?: string;
  avatar_color?: string;
  avatar_url?: string;
  role: string;
  is_bot?: boolean;
  identity_pubkey: string;
  pqc_kem_pubkey?: string;
  status_text: string;
  status_color: string;
  online: boolean;
  platforms?: string[];
  presence_status?: "online" | "idle" | "dnd";
  online_device_ids: string[];
  permissions?: UserPermissions;
}

export interface Reaction {
  user_id: string;
  emoji: string;
}

export interface TodoCheck {
  item_idx: number;
  done: boolean;
}

export interface PollData {
  question: string;
  options: string[];
  multi?: boolean;
}

export interface PollVote {
  option_idx: number;
  user_id: string;
}

export interface ChatMessage {
  seq: number;
  message_id: string;
  channel_id: string;
  sender_user_id: string;
  sender_device_id: string;
  key_epoch: number;
  text: string;
  reply_to?: string;
  thread_root_id?: string;
  poll?: PollData;
  poll_votes?: PollVote[];
  file_blob_id?: string;
  file_name?: string;
  file_size?: number;
  file_width?: number;
  file_height?: number;
  file_key?: string;
  file_encryption_version?: number;
  file_id?: string;
  file_chunk_size?: number;
  file_chunk_count?: number;
  created_at: number;
  edited_at?: number;
  deleted?: boolean;
  is_system?: boolean;
  system_type?: string;
  silent?: boolean;
  pinned?: boolean;
  reactions?: Reaction[];
  todo_checks?: TodoCheck[];
  delivery_status?: "sending" | "sent" | "failed";
}
