const languages = [
  {
    code: 'en',
    flag: 'flag-icon flag-icon-gb',
    subdomain: 'en',
    locale: 'en-GB',
    name: 'English',
  },
  {
    code: 'zh',
    flag: 'flag-icon flag-icon-cn',
    subdomain: 'zh',
    locale: 'zh-CN',
    name: '中文',
  },
  {
    code: 'ru',
    flag: 'flag-icon flag-icon-ru',
    subdomain: 'ru',
    locale: 'ru',
    name: 'Русский',
  },
  {
    code: 'pt-br',
    flag: 'flag-icon flag-icon-br',
    subdomain: 'br',
    locale: 'pt-BR',
    name: 'Português brasileiro',
  },
  {
    code: 'fr',
    flag: 'flag-icon flag-icon-fr',
    subdomain: 'fr',
    locale: 'fr',
    name: 'Français',
  },
  {
    code: 'be',
    flag: 'flag-icon flag-icon-by',
    subdomain: 'be',
    locale: 'be',
    name: 'Беларуская',
  },
  {
    code: 'uk',
    flag: 'flag-icon flag-icon-ua',
    subdomain: 'uk',
    locale: 'uk',
    name: 'Українська',
  },
  {
    code: 'es',
    flag: 'flag-icon flag-icon-es',
    subdomain: 'es',
    locale: 'es-ES',
    name: 'Español',
  },
  {
    code: 'it',
    flag: 'flag-icon flag-icon-it',
    subdomain: 'it',
    locale: 'it',
    name: 'Italiano',
  },
  {
    code: 'he',
    flag: 'flag-icon flag-icon-he',
    subdomain: 'he',
    locale: 'he',
    name: 'עִברִית',
  },
  {
    code: 'de',
    flag: 'flag-icon flag-icon-de',
    subdomain: 'de',
    locale: 'de',
    name: 'Deutsch',
  },
  {
    code: 'ja',
    flag: 'flag-icon flag-icon-jp',
    subdomain: 'ja',
    locale: 'ja',
    name: '日本語',
  },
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
