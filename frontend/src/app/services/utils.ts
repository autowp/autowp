import {Date as GrpcDate} from '@grpc/google/type/date.pb';
import {sprintf} from 'sprintf-js';

export const parseStringToGrpcDate = (date: string): GrpcDate => {
  const [year = 0, month = 0, day = 0] = date.split('-').map((part) => Number.parseInt(part, 10));

  return new GrpcDate({day, month, year});
};

export const formatGrpcDate = (value: GrpcDate): string => {
  return formatDate(parseGrpcDate(value));
};

export const formatDate = (value: Date): string => {
  return sprintf('%04d-%02d-%02d', value.getFullYear(), value.getMonth() + 1, value.getDate());
};

export const parseGrpcDate = (value: GrpcDate): Date => {
  return new Date(value.year, value.month - 1, value.day, 0, 0, 0, 0);
};
