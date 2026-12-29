import {CalendarDate} from '@grpc/models';
import {sprintf} from 'sprintf-js';

export const parseCalendarDate = (date: string): CalendarDate => {
  const [year = 0, month = 0, day = 0] = date.split('-').map((part) => Number.parseInt(part, 10));

  return CalendarDate.create({day, month, year});
};

export const formatCalendarDate = (value: CalendarDate): string => {
  return formatDate(calendarDateToDate(value));
};

export const formatDate = (value: Date): string => {
  return sprintf('%04d-%02d-%02d', value.getFullYear(), value.getMonth() + 1, value.getDate());
};

export const calendarDateToDate = (value: CalendarDate): Date => {
  return new Date(value.year, value.month - 1, value.day, 0, 0, 0, 0);
};
