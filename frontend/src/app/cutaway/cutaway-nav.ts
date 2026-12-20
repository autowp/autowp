import {ChangeDetectionStrategy, Component, input} from '@angular/core';
import {RouterLink} from '@angular/router';

@Component({
  selector: 'app-cutaway-nav',
  imports: [RouterLink],
  templateUrl: './cutaway-nav.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CutawayNav {
  readonly active = input.required<'authors' | 'brands' | 'pictures'>();
}
