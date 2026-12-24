type AnalyticsWindow = Window & {
  [key: `ga-disable-${string}`]: boolean;
  dataLayer?: unknown[];
  gtag?: (...args: unknown[]) => void;
};

// Only the latest allowed route is retained while the script loads.
export function createPageTracker(measurementId: string, windowRef: Window, doc: Document) {
  const win = windowRef as AnalyticsWindow;
  const disabled = `ga-disable-${measurementId}` as const;
  let loading = false;
  let initialized = false;
  let current = '';
  let previous = '';

  function send() {
    if (win[disabled] || !current || current === previous || !win.gtag) return;
    if (!initialized) {
      win.gtag('js', new Date());
      initialized = true;
    }
    const page = {page_location: current, page_referrer: previous};
    win.gtag('config', measurementId, {
      ...page,
      send_page_view: false,
      anonymize_ip: true,
      allow_google_signals: false,
    });
    win.gtag('event', 'page_view', {...page, send_to: measurementId});
    previous = current;
  }

  return (path: null | string) => {
    win[disabled] = path === null;
    if (path === null) {
      current = '';
      previous = '';
      return;
    }
    current = win.location.origin + (path.split(/[?#]/u, 1)[0] ?? '/');
    if (win.gtag) {
      send();
      return;
    }
    if (loading) return;
    loading = true;
    const dataLayer = (win.dataLayer ??= []);
    const script = doc.createElement('script');
    script.async = true;
    script.referrerPolicy = 'no-referrer';
    script.src = 'https://www.googletagmanager.com/gtag/js?id=' + encodeURIComponent(measurementId);
    script.addEventListener('load', () => {
      win.gtag = function () {
        // eslint-disable-next-line prefer-rest-params -- gtag.js distinguishes Arguments commands from dataLayer arrays.
        dataLayer.push(arguments);
      };

      send();
    });
    script.addEventListener('error', () => {
      loading = false;
      script.remove();
    });
    doc.head.append(script);
  };
}
