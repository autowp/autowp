function language(code: string, locale: string, name: string, flag = code, subdomain = code) {
  return {code, flag: 'flag-icon flag-icon-' + flag, subdomain, locale, name};
}

const languages = [
  language('en', 'en-GB', 'English', 'gb'),
  language('zh', 'zh-CN', '中文', 'cn'),
  language('ru', 'ru', 'Русский'),
  language('pt-br', 'pt-BR', 'Português brasileiro', 'br', 'br'),
  language('fr', 'fr', 'Français'),
  language('be', 'be', 'Беларуская', 'by'),
  language('uk', 'uk', 'Українська', 'ua'),
  language('es', 'es-ES', 'Español'),
  language('it', 'it', 'Italiano'),
  language('he', 'he', 'עִברִית'),
  language('de', 'de', 'Deutsch'),
  language('ja', 'ja', '日本語', 'jp'),
];

export function createEnvironment(production: boolean) {
  const domain = production ? '.wheelsage.org' : '.localhost';

  return {
    apiUrl: '',
    gaTrackingId: production ? 'G-611KDM03DX' : '',
    grpcHost: '',
    // eslint-disable-next-line sonarjs/no-clear-text-protocols -- SSR uses the internal gRPC service on the cluster network.
    ssrGrpcHost: production ? 'http://localhost:8080' : 'http://goautowp-serve:8080',
    keycloak: {
      clientId: 'frontend',
      realm: 'autowp',
      url: production ? 'https://auth.wheelsage.org/auth/' : 'http://localhost:8081/',
    },
    languages: languages.map(({subdomain, ...language}) => ({
      ...language,
      hostname: production && language.code === 'ru' ? 'www.autowp.ru' : subdomain + domain,
    })),
    production,
  };
}
