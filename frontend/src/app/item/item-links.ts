import type {Item} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {AuthService, Role} from '@services/auth-service';

@Component({
  selector: 'app-item-links',
  imports: [RouterLink],
  templateUrl: './item-links.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ItemLinks {
  protected readonly isModer = inject(AuthService).hasRole(Role.MODER);
  readonly entry = input.required<Item>();
  readonly showTwins = input(true);
}
