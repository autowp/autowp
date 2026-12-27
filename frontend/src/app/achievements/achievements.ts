import type {AchievementStatsList} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed} from '@angular/core';
import {publicApiResource} from '@services/public-api-resource';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {ACHIEVEMENT_CODES, getAchievementDescriptionTranslation, getAchievementTranslation} from '@utils/translations';

interface AchievementGroup {
  codes: string[];
  title: null | string;
}

const SERIES: {prefix: string; title: string}[] = [
  {prefix: 'picture-inspector-', title: $localize`Picture Inspector`},
  {prefix: 'picture-buster-', title: $localize`Picture Buster`},
  {prefix: 'spec-master-', title: $localize`Spec Master`},
  {prefix: 'commentator-', title: $localize`Commentator`},
];

function buildGroups(codes: string[]): AchievementGroup[] {
  const used = new Set<string>();

  const groups = SERIES.map((series) => {
    const seriesCodes = codes.filter((code) => code.startsWith(series.prefix));
    seriesCodes.forEach((code) => used.add(code));

    return {title: series.title, codes: seriesCodes};
  });

  const rest = codes.filter((code) => !used.has(code));

  return [{title: null, codes: rest}, ...groups];
}

@Component({
  selector: 'app-achievements',
  imports: [ResourceStatus],
  templateUrl: './achievements.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Achievements {
  protected readonly groups: AchievementGroup[] = buildGroups(ACHIEVEMENT_CODES);
  protected readonly countsResource = publicApiResource<AchievementStatsList.AsProtobufJSON>(() => ({
    url: 'achievements/statistics',
  }));
  protected readonly counts = computed(() =>
    this.countsResource.hasValue()
      ? Object.fromEntries((this.countsResource.value().items ?? []).map((item) => [item.code, item.usersCount]))
      : undefined,
  );

  protected getAchievementTranslation(code: string): string {
    return getAchievementTranslation(code);
  }

  protected getAchievementDescriptionTranslation(code: string): string {
    return getAchievementDescriptionTranslation(code);
  }
}
