import type {ElementRef} from '@angular/core';
import type {FormValueControl} from '@angular/forms/signals';
import type {LatLng, Layer, LeafletMouseEvent, Map, MapOptions} from 'leaflet';

import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  effect,
  inject,
  input,
  model,
  output,
  signal,
  viewChild,
} from '@angular/core';
import {disabled, form, FormField} from '@angular/forms/signals';
import {LeafletModule} from '@bluehalo/ngx-leaflet';
import {icon, latLng, marker, tileLayer} from 'leaflet';

export interface Point {
  lat: null | number;
  lng: null | number;
}

const DEFAULT_LAT = 54.526,
  DEFAULT_LNG = 15.2551;

function coordinate(input: string, limit: number): null | number {
  const text = input.trim();
  if (!text) return null;
  const n = Number(text);
  return /^[+-]?(?:\d+(?:\.\d*)?|\.\d+)$/u.test(text) && Math.abs(n) <= limit ? n : Number.NaN;
}

export function validPoint({lat, lng}: Point) {
  return (
    (lat === null && lng === null) || (lat !== null && lng !== null && Math.abs(lat) <= 90 && Math.abs(lng) <= 180)
  );
}

@Component({
  selector: 'app-map-point',
  imports: [FormField, LeafletModule],
  templateUrl: './map-point.html',
  styleUrl: './map-point.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MapPoint implements FormValueControl<Point> {
  readonly #cdr = inject(ChangeDetectorRef);

  protected markers: Layer[] = [];
  readonly value = model<Point>({lat: null, lng: null});
  readonly disabled = input(false);
  readonly touch = output();
  private readonly latitude = viewChild.required<ElementRef<HTMLInputElement>>('latitude');
  #lastEmittedPoint: Point | undefined;
  readonly #coordinates = signal({lat: '', lng: ''});
  protected readonly coordinatesForm = form(this.#coordinates, (path) => {
    disabled(path, {when: () => this.disabled()});
  });

  protected center = latLng(DEFAULT_LAT, DEFAULT_LNG);

  protected readonly mapOptions: MapOptions = {
    center: latLng(DEFAULT_LAT, DEFAULT_LNG),
    dragging: true,
    layers: [
      tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', {
        maxZoom: 18,
      }),
    ],
    zoom: 8,
  };

  constructor() {
    effect(() => {
      const point = this.value();
      // Keep the user's coordinate text while our own value change propagates back.
      const emitted = point === this.#lastEmittedPoint;
      this.#lastEmittedPoint = undefined;
      if (!emitted) this.syncPoint(point);
    });
  }

  focus(options?: FocusOptions): void {
    this.latitude().nativeElement.focus(options);
  }

  private syncPoint(point: Point): void {
    const {lat, lng} = point;

    this.#coordinates.set({lat: lat === null ? '' : String(lat), lng: lng === null ? '' : String(lng)});

    const ll = lat !== null && lng !== null && validPoint(point) ? latLng(lat, lng) : null;
    if (ll) {
      this.center = ll;
      this.mapOptions.center = ll;
    }
    this.setMarker(ll);
    this.#cdr.markForCheck();
  }

  protected onMapReady(lmap: Map) {
    lmap.on('click', (event: LeafletMouseEvent) => {
      if (this.disabled()) return;
      const point = event.latlng.wrap();
      this.center = point;
      this.mapOptions.center = point;
      this.setMarker(point);

      this.#coordinates.set({lat: String(point.lat), lng: String(point.lng)});

      this.markAsTouched();
      this.emitPoint({lat: point.lat, lng: point.lng});

      this.#cdr.markForCheck();
    });
  }

  protected coordsChanged() {
    if (this.disabled()) return;
    const lat = coordinate(this.#coordinates().lat, 90);
    const lng = coordinate(this.#coordinates().lng, 180);
    const point = {lat, lng};
    const ll = lat !== null && lng !== null && validPoint(point) ? latLng(lat, lng) : null;
    if (ll) {
      this.center = ll;
      this.mapOptions.center = ll;
    }
    this.setMarker(ll);
    this.emitPoint(point);
    this.#cdr.markForCheck();
  }

  protected markAsTouched(): void {
    this.touch.emit();
  }

  private emitPoint(point: Point): void {
    this.#lastEmittedPoint = point;
    this.value.set(point);
  }

  protected setMarker(ll: LatLng | null) {
    this.markers = ll
      ? [
          marker(ll, {
            icon: icon({
              iconAnchor: [13, 41],
              iconSize: [25, 41],
              iconUrl: 'assets/marker-icon.png',
              shadowUrl: 'assets/marker-shadow.png',
            }),
          }),
        ]
      : [];

    this.#cdr.markForCheck();
  }
}
