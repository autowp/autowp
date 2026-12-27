import type {ListTopicsResponse, Topic} from '@grpc/spec.pb';

export interface TopicChange {
  action: 'closed' | 'deleted' | 'normal' | 'unsubscribe';
  topic: Topic.AsProtobufJSON;
}

export function applyTopicChange(data: ListTopicsResponse.AsProtobufJSON, {topic, action}: TopicChange) {
  const items = data.items ?? [];
  if (!items.includes(topic)) return data;
  if (action === 'unsubscribe' || action === 'deleted') {
    const pages = data.paginator;
    // A non-final page needs a replacement row from the next page.
    if (pages && (pages.current < pages.pageCount || (pages.current > 1 && items.length === 1))) return;
    return {
      ...data,
      items: items.filter((item) => item !== topic),
      paginator: pages
        ? {...pages, totalItemCount: pages.totalItemCount - 1, pageCount: items.length === 1 ? 0 : pages.pageCount}
        : null,
    };
  }
  return {...data, items: items.map((item) => (item === topic ? {...topic, status: action} : item))};
}
