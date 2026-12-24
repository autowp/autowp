import type {OnInit} from '@angular/core';
import type {FieldTree} from '@angular/forms/signals';
import type {LatLng, LeafletMouseEvent, Map, Marker} from 'leaflet';

import {ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, linkedSignal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, maxLength, submit, validate} from '@angular/forms/signals';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {LeafletModule} from '@bluehalo/ngx-leaflet';
import {LatLng as grpcLatLng} from '@grpc/google/type/latlng.pb';
import {Picture, PictureListOptions, PicturesRequest, UpdatePictureRequest} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {isNotFoundError, notFoundError} from 'app/grpc';
import {icon, latLng, marker, tileLayer} from 'leaflet';
import {firstValueFrom, map} from 'rxjs';

import {ToastsService} from '../../../../toasts/toasts.service';

interface PointForm {
  lat: string;
  lng: string;
}

function createMarker(lat: number, lng: number): Marker {
  return marker([lat, lng], {
    icon: icon({
      iconAnchor: [13, 41],
      iconSize: [25, 41],
      iconUrl: 'assets/marker-icon.png',
      shadowUrl: 'assets/marker-shadow.png',
    }),
  });
}

function normalizeLat(lat: number) {
  return Math.max(-90, Math.min(lat, 90));
}

function normalizeLng(lng: number) {
  lng = ((lng - 180) % 360) + 180;
  return ((lng + 180) % 360) - 180;
}

@Component({
  selector: 'app-moder-pictures-place',
  imports: [RouterLink, FormField, LeafletModule, ResourceStatus],
  templateUrl: './moder-pictures-item-place.html',
  styleUrl: './moder-pictures-item-place.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerPicturesItemPlace implements OnInit {
  readonly #router = inject(Router);
  readonly #notFound = inject(NotFoundService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #toastService = inject(ToastsService);

  readonly #destroy = inject(DestroyRef);
  readonly #id = toSignal(this.#route.paramMap.pipe(map((params) => params.get('id') ?? '')), {requireSync: true});
  protected readonly resource = rxResource({
    params: this.#id,
    stream: ({params: id}) =>
      /^[1-9]\d*$/u.test(id)
        ? this.#picturesClient.getPicture(new PicturesRequest({options: new PictureListOptions({id})}))
        : notFoundError(),
  });
  protected readonly picture = computed(() => (this.resource.hasValue() ? this.resource.value() : undefined));
  readonly #pointModel = linkedSignal(() => {
    const point = this.picture()?.point;
    return {lat: point ? String(point.latitude) : '', lng: point ? String(point.longitude) : ''};
  });
  protected readonly form = form(this.#pointModel, (path) => {
    disabled(path, {when: ({state}) => state.submitting()});
    for (const [coordinate, other, limit] of [
      [path.lat, path.lng, 90],
      [path.lng, path.lat, 180],
    ] as const) {
      maxLength(coordinate, 20);
      validate(coordinate, ({value, valueOf}) => {
        const input = value().trim();
        if (!input) return valueOf(other).trim() ? {kind: 'required'} : undefined;
        return Math.abs(Number(input)) <= limit ? undefined : {kind: 'coordinate'};
      });
    }
  });

  protected readonly mapOptions = computed(() => {
    const formValues = this.#pointModel();
    let center = latLng(55.7423627, 37.6786422);

    const leafletOptions = {
      center: center,
      layers: [
        tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', {
          maxZoom: 18,
        }),
      ],
      zoom: 8,
    };

    const lat = formValues.lat.trim() ? Number(formValues.lat) : Number.NaN;
    const lng = formValues.lng.trim() ? Number(formValues.lng) : Number.NaN;

    const markers: Marker[] = [];

    let ll = null;
    if (Math.abs(lat) <= 90 && Math.abs(lng) <= 180) {
      ll = latLng([lat, lng]);
    }
    if (ll) {
      markers.push(createMarker(ll.lat, ll.lng));
      center = ll;
      leafletOptions.center = ll;
    }

    return {center, leafletOptions, markers};
  });

  constructor() {
    effect(() => {
      if (isNotFoundError(this.resource.error())) this.#notFound.report();
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_PICTURE,
    });
  }

  protected onMapReady(lmap: Map) {
    lmap.on('click', (event: LeafletMouseEvent) => {
      if (this.form().submitting()) return;
      const ll: LatLng = event.latlng;
      const lat = normalizeLat(ll.lat);
      const lng = normalizeLng(ll.lng);
      this.#pointModel.set({
        lat: lat + '',
        lng: lng + '',
      });
    });
  }

  protected doSubmit(field: FieldTree<PointForm>, picture: Picture): void {
    if (picture.id !== this.#route.snapshot.paramMap.get('id') || this.#router.currentNavigation()) return;
    const navigation = this.#router.lastSuccessfulNavigation();
    void submit(field, async () => {
      const value = field().value();
      try {
        await firstValueFrom(
          this.#picturesClient.updatePicture(
            new UpdatePictureRequest({
              picture: new Picture({
                id: picture.id,
                point: value.lat.trim()
                  ? new grpcLatLng({
                      latitude: Number(value.lat),
                      longitude: Number(value.lng),
                    })
                  : undefined,
              }),
              updateMask: new FieldMask({paths: ['point']}),
            }),
          ),
        );
        if (
          this.#destroy.destroyed ||
          this.#router.currentNavigation() ||
          this.#router.lastSuccessfulNavigation() !== navigation
        )
          return;
        void this.#router.navigate(['/moder/pictures', picture.id]);
      } catch (error: unknown) {
        this.#toastService.handleError(error);
      }
    });
  }
}
