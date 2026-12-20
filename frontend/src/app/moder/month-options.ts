export function monthOptions(language: string, emptyValue: null | number) {
  const options: {name: string; value: null | number}[] = [{name: '--', value: emptyValue}];
  if (language) {
    const formatter = new Intl.DateTimeFormat(language, {month: 'long', timeZone: 'UTC'});
    for (let month = 0; month < 12; month++) {
      const name = formatter.format(Date.UTC(2000, month, 1));
      options.push({name: String(month + 1).padStart(2, '0') + ' - ' + name, value: month + 1});
    }
  }
  return options;
}
