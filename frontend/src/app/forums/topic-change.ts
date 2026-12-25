import {ListTopicsResponse, Pages, Topic} from '@grpc/spec.pb';

export interface TopicChange {
  action: 'closed' | 'deleted' | 'normal' | 'unsubscribe';
  topic: Topic;
}

export function applyTopicChange(data: ListTopicsResponse, {topic, action}: TopicChange) {
  const items = data.items ?? [];
  if (!items.includes(topic)) return data;
  if (action === 'unsubscribe' || action === 'deleted') {
    const pages = data.paginator;
    // A non-final page needs a replacement row from the next page.
    if (pages && (pages.current < pages.pageCount || (pages.current > 1 && items.length === 1))) return;
    return Object.assign(new ListTopicsResponse(), data, {
      items: items.filter((item) => item !== topic),
      paginator: pages
        ? Object.assign(new Pages(), pages, {
            totalItemCount: pages.totalItemCount - 1,
            pageCount: items.length === 1 ? 0 : pages.pageCount,
          })
        : undefined,
    });
  }
  return Object.assign(new ListTopicsResponse(), data, {
    items: items.map((item) => (item === topic ? Object.assign(new Topic(), topic, {status: action}) : item)),
  });
}
