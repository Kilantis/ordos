import { get, mutate } from "./http";
import type {
  Conversation,
  ConversationPageOfConversation,
  MessagePage,
  NewConversation,
} from "./contract";
export type { Conversation, NewConversation } from "./contract";
export type { ConversationNumbered as StoredMessage } from "./contract";

export interface ConversationFilters {
  q?: string;
  elementType?: string;
  elementId?: string;
  run?: string;
  jobRun?: string;
  source?: Conversation["source"];
}

// The conversations of agents, newest first.
export function conversations(
  filters: ConversationFilters,
  page: { cursor?: string; limit: number },
) {
  return get<ConversationPageOfConversation>("/conversations", {
    query: { ...filters, pageSize: page.limit, pageToken: page.cursor },
  });
}

export function conversation(id: string) {
  return get<Conversation>(`/conversations/${encodeURIComponent(id)}`);
}

export function conversationMessages(id: string, after: number) {
  return get<MessagePage>(
    `/conversations/${encodeURIComponent(id)}/messages`,
    { query: { after, limit: 100 } },
  );
}

export function uploadConversation(upload: NewConversation) {
  return mutate<Conversation>("POST", "/conversations", { body: upload });
}
