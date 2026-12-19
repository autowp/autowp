import {AsyncPipe, CurrencyPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {DonationsClient} from '@grpc/spec.pbsc';
import {NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {Empty} from '@ngx-grpc/well-known-types';
import {LanguageService} from '@services/language';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {map} from 'rxjs';

import {ethToEur, eurToRub} from '../../currencies';

const rates: Record<string, number> = {
  'ETH': ethToEur,
  'EUR': 1,
  'RUB': 1 / eurToRub,
};

@Component({
  selector: 'app-index-donate',
  imports: [NgbTooltip, AsyncPipe, CurrencyPipe, TimeAgoPipe],
  templateUrl: './index-donate.html',
  styleUrl: './index-donate.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class IndexDonate {
  protected readonly languageService = inject(LanguageService);
  readonly #donations = inject(DonationsClient);

  protected readonly goal = 2500;
  readonly #monthlyCharge = 161.88;

  protected readonly state$ = this.#donations.getTransactions(new Empty()).pipe(
    map((res) => {
      const operations = (res.items ?? []).flatMap((operation) => {
        const rate = rates[operation.currency];
        return rate === undefined ? [] : [{operation, normalizedSum: (rate * operation.sum) / 100}];
      });
      const donations = operations
        .filter(({operation}) => operation.sum > 0)
        .map(({operation: d, normalizedSum}) => ({
          contributor: d.contributor,
          createdAt: d.createTime,
          currency: d.currency,
          normalizedSum,
          purpose: d.purpose,
          sum: d.sum / 100,
        }));
      const charges = operations.filter(({operation}) => operation.sum < 0);
      const totalChargesSum = charges.reduce((sum, d) => sum + d.normalizedSum, 0);
      const totalDonationsSum = donations.reduce((sum, d) => sum + d.normalizedSum, 0);

      const total = Math.max(-totalChargesSum + this.#monthlyCharge, totalDonationsSum);

      return {
        charges: charges.map(({operation: o, normalizedSum}) => ({
          createdAt: o.createTime,
          currency: o.currency,
          percent: (-100 * normalizedSum) / total,
          purpose: o.purpose,
          sum: o.sum / 100,
        })),
        donations: donations.map((o) => ({
          contributor: o.contributor,
          createdAt: o.createdAt,
          currency: o.currency,
          percent: (100 * o.normalizedSum) / total,
          sum: o.sum,
        })),
        monthlyCharge: this.#monthlyCharge,
        monthlyChargePercent: (100 * this.#monthlyCharge) / total,
      };
    }),
  );
}
