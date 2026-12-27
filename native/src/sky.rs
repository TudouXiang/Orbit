//! Orbit's native title illustration. The sphere is shaded procedurally once,
//! at 2x resolution. Resizing, scrolling and orbit motion reuse that texture.
use eframe::egui::{
    pos2, vec2, Color32, ColorImage, Id, Painter, Pos2, Rect, TextureHandle, TextureOptions, Vec2,
};
use std::f32::consts::TAU;

const WIDTH: f32 = 414.;
const HEIGHT: f32 = 160.;
const CENTER: Vec2 = vec2(247., 79.);
const RADIUS: f32 = 46.;
const SAMPLES: usize = 2;
const BG: Rgb = [18., 20., 29.];
type Rgb = [f32; 3];

// Orbits share the same projection for static arcs and moving satellites.
struct Orbit {
    axis: Vec2,
    a: f32,
    b: f32,
    light: Rgb,
}

const ORBITS: [Orbit; 2] = [
    Orbit {
        axis: vec2(0.963_771, -0.266_731),
        a: 142.,
        b: 27.5,
        light: [196., 210., 255.],
    },
    Orbit {
        axis: vec2(0.905_752, 0.423_676),
        a: 102.,
        b: 42.,
        light: [133., 226., 241.],
    },
];

pub fn draw(p: &Painter, rect: Rect, phase: f32) {
    if !rect.is_positive() || !p.clip_rect().intersects(rect) {
        return;
    }
    let key = Id::new("orbit-deep-sky");
    let texture = p
        .ctx()
        .data(|d| d.get_temp::<TextureHandle>(key))
        .unwrap_or_else(|| {
            let image = p
                .ctx()
                .load_texture("Orbit • Polaris", render(), TextureOptions::LINEAR);
            p.ctx().data_mut(|d| d.insert_temp(key, image.clone()));
            image
        });
    let p = p.with_clip_rect(rect);
    let k = (rect.height() / HEIGHT).min(rect.width() / WIDTH);
    let origin = pos2(rect.right() - WIDTH * k, rect.center().y - HEIGHT * 0.5 * k);
    let bounds = Rect::from_min_size(origin, vec2(WIDTH, HEIGHT) * k);
    p.image(
        texture.id(),
        bounds,
        Rect::from_min_max(Pos2::ZERO, pos2(1., 1.)),
        Color32::WHITE,
    );

    let t = phase.rem_euclid(1.) * TAU;
    let center = origin + CENTER * k;
    ORBITS[0].satellite(&p, center, k, t + 0.49, [255, 227, 182]);
    ORBITS[1].satellite(&p, center, k, 2. * t + 2.56, [152, 249, 235]);
}

fn mix(a: Rgb, b: Rgb, t: f32) -> Rgb {
    let t = t.clamp(0., 1.);
    [
        a[0] + t * (b[0] - a[0]),
        a[1] + t * (b[1] - a[1]),
        a[2] + t * (b[2] - a[2]),
    ]
}

fn smooth(t: f32) -> f32 {
    let t = t.clamp(0., 1.);
    t * t * (3. - 2. * t)
}

fn glow(d: f32, radius: f32) -> f32 {
    let q = d / radius;
    1. / (1. + q * q)
}

fn pixel(rgb: Rgb) -> Color32 {
    Color32::from_rgb(
        rgb[0].round() as u8,
        rgb[1].round() as u8,
        rgb[2].round() as u8,
    )
}

impl Orbit {
    fn point(&self, t: f32) -> Vec2 {
        let (s, c) = t.sin_cos();
        self.axis * (self.a * c) - self.axis.rot90() * (self.b * s)
    }

    fn satellite(&self, p: &Painter, center: Pos2, k: f32, t: f32, tint: [u8; 3]) {
        let position = self.point(t);
        let visible = if t.sin() < 0. {
            smooth((position.length() - RADIUS + 1.) / 7.)
        } else {
            1.
        };
        if visible <= 0. {
            return;
        }
        let screen = center + position * k;
        let [r, g, b] = tint;
        for (radius, alpha) in [(9., 10.), (6., 19.), (4., 48.), (2.6, 205.)] {
            p.circle_filled(
                screen,
                radius * k,
                Color32::from_rgba_unmultiplied(r, g, b, (alpha * visible) as u8),
            );
        }
        p.circle_filled(
            screen,
            1.45 * k,
            Color32::from_white_alpha((visible * 255.) as u8),
        );
        let mut prev = screen;
        for i in 1..=6 {
            let next = center + self.point(t - i as f32 * 0.026) * k;
            let tail = visible * (1. - i as f32 / 7.);
            p.line_segment(
                [prev, next],
                (
                    1.15 * k,
                    Color32::from_rgba_unmultiplied(r, g, b, (tail * 161.) as u8),
                ),
            );
            prev = next;
        }
    }

    fn shade(&self, color: Rgb, v: Vec2, distance: f32, primary: bool) -> Rgb {
        let major = v.dot(self.axis) / self.a;
        let minor = -v.dot(self.axis.rot90()) / self.b;
        if minor < 0. && distance < RADIUS {
            return color;
        }
        let q = major * major + minor * minor;
        if !(0.47..1.7).contains(&q) {
            return color;
        }
        // First-order distance to the ellipse keeps the fine filament a constant
        // width without an expensive nearest-point search for each sample.
        let d = (q - 1.) * 0.5 / vec2(major / self.a, minor / self.b).length();
        let front = smooth(minor * 0.5 + 0.5);
        let strength = if primary {
            0.44 + 0.50 * front
        } else {
            0.20 + 0.30 * front
        };
        let edge = 0.63 * glow(d, 0.42) + 0.14 * glow(d, 1.22);
        let aura = if primary {
            0.074 * glow(d, 3.4) + 0.19 * glow(d + 2.7, 0.25) + 0.13 * glow(d - 3.8, 0.32)
        } else {
            0.05 * glow(d, 1.8)
        };
        let surface = if primary && distance < RADIUS {
            mix(color, [10., 14., 44.], 0.32 * glow(d - 2., 1.4))
        } else {
            color
        };
        mix(surface, self.light, (edge + aura) * strength)
    }
}

// Project the visible hemisphere onto a tilted polar axis. Vary the latitude
// along each streamline so the clouds wrap around the sphere near the limb.
fn atmosphere(v: Vec2, distance: f32, grain: f32) -> Rgb {
    let n = v / RADIUS;
    let z = (1. - n.length_sq()).max(0.).sqrt();
    let latitude = n.dot(vec2(0.254, 0.935)) + 0.245 * z;
    let flow = 0.035 * (n.x * 6. + latitude * 4. + z * 2.5).sin()
        + 0.014 * (n.x * 15. - latitude * 5.).cos();
    let h = latitude + flow;
    let belt = 0.42 * (h * 19.).sin()
        + 0.21 * (h * 44. + n.x * 1.6).sin()
        + 0.13 * (h * 96. - z * 3.).sin()
        + 0.065 * (h * 230.).sin();
    let light = n.dot(vec2(-0.675, -0.702)) + z * 0.214;
    let day = smooth((light + 0.18) * 1.15);
    let violet = mix(
        [70., 72., 154.],
        [158., 134., 231.],
        0.53 - 0.43 * n.y + belt * 0.42,
    );
    let air = mix(
        violet,
        [76., 159., 224.],
        smooth(0.12 - n.x * 0.88 + 0.36 * belt),
    );
    let night = mix(
        [11., 14., 30.],
        [51., 48., 106.],
        smooth(0.51 + light * 0.58 + 0.09 * belt),
    );
    let mut color = mix(night, air, day);
    let haze = 0.36 * smooth((light - 0.39) / 0.61) + (0.10 * belt + grain * 0.03) * day;
    color = mix(color, [204., 210., 255.], haze);
    let limb = (distance / RADIUS).clamp(0., 1.);
    let rim = mix([135., 125., 255.], [167., 239., 255.], 0.37 - n.x * 0.74);
    color = mix(color, rim, (0.23 + 0.35 * day) * limb.powi(8));
    mix(
        color,
        [218., 239., 255.],
        (0.18 + 0.72 * day) * limb.powi(66),
    )
}

fn fade(pt: Vec2) -> f32 {
    let x = smooth((pt.x - 23.) / 124.) * smooth((WIDTH - 1. - pt.x) / 26.);
    let y = smooth((pt.y - 1.) / 22.) * smooth((HEIGHT - 1. - pt.y) / 25.);
    x * y
}

fn render() -> ColorImage {
    let scale = SAMPLES as f32;
    let size = [WIDTH as usize * SAMPLES, HEIGHT as usize * SAMPLES];
    let mut image = ColorImage::new(size, pixel(BG));
    let mut seed = 0xa4c0_48d1_u32;
    let mut random = || {
        seed = seed.wrapping_mul(1_664_525).wrapping_add(1_013_904_223);
        (seed >> 8) as f32 / 16_777_216.
    };
    for (y, row) in image.pixels.chunks_exact_mut(size[0]).enumerate() {
        for (x, out) in row.iter_mut().enumerate() {
            let pt = vec2(x as f32 + 0.5, y as f32 + 0.5) / scale;
            let opacity = fade(pt);
            if opacity == 0. {
                continue;
            }
            let grain = random() - 0.5;
            let v = pt - CENTER;
            let d = v.length();
            let offset = v.y + 0.30 * v.x;
            let fog = glow(offset, 25.) * glow(v.x + 18., 137.);
            let blue = glow((v - vec2(-43., -32.)).length(), 45.);
            let violet = glow((v - vec2(26., 16.)).length(), 63.);
            let mut color = [
                BG[0] + 10. * fog + 12. * blue + 23. * violet + 2.6 * grain,
                BG[1] + 12. * fog + 26. * blue + 11. * violet + 2.6 * grain,
                BG[2] + 31. * fog + 47. * blue + 49. * violet + 4.4 * grain,
            ];
            let gap = d - RADIUS;
            if gap <= 0.5 {
                color = mix(color, atmosphere(v, d, grain), smooth(0.5 - gap));
            } else {
                let lit = smooth(0.55 - (v.x + v.y) * 0.008);
                color = mix(
                    color,
                    [144., 183., 255.],
                    (0.12 + 0.54 * lit) * (0.56 * glow(gap, 1.5) + 0.34 * glow(gap, 8.)),
                );
            }
            color = ORBITS[1].shade(color, v, d, false);
            color = ORBITS[0].shade(color, v, d, true);
            *out = pixel(mix(BG, color, opacity));
        }
    }
    // A sparse blue-white field, with very small warm specks following the
    // dusty equatorial plane. Keep tiny stars fixed even during animation.
    for i in 0..430 {
        let x = random() * WIDTH;
        let y = if i < 190 {
            random() * HEIGHT
        } else {
            CENTER.y - 0.30 * (x - CENTER.x) + 55. * (random() + random() - 1.)
        };
        let radius = if i < 190 {
            0.8 + random() * 1.35
        } else {
            0.6 + random() * 0.65
        };
        star(
            &mut image,
            vec2(x, y),
            radius,
            (0.2 + random() * 0.65) * if i < 190 { 1. } else { 0.56 },
        );
    }
    for (x, y, r) in [
        (124., 84., 3.5),
        (166., 35., 4.5),
        (295., 22., 3.1),
        (359., 86., 5.1),
        (187., 133., 3.3),
        (323., 122., 2.8),
    ] {
        star(&mut image, vec2(x, y), r, 0.98);
    }
    image
}

fn star(image: &mut ColorImage, pt: Vec2, radius: f32, strength: f32) {
    let strength = strength * fade(pt);
    if strength < 0.01 || (pt - CENTER).length() <= RADIUS + radius {
        return;
    }
    let scale = SAMPLES as f32;
    let upper = (pt - Vec2::splat(radius)) * scale;
    let lower = (pt + Vec2::splat(radius)) * scale;
    for y in upper.y as usize..(lower.y.ceil() as usize).min(image.size[1]) {
        for x in upper.x as usize..(lower.x.ceil() as usize).min(image.size[0]) {
            let delta = vec2(x as f32 + 0.5, y as f32 + 0.5) / scale - pt;
            let distance = delta.length();
            let shine = if radius > 2.5 {
                let spikes = glow(delta.x, 0.21) + glow(delta.y, 0.22);
                glow(distance, 0.64) + smooth(1. - distance / radius) * spikes * 0.80
            } else {
                smooth(1. - distance / radius)
            };
            let cell = &mut image.pixels[y * image.size[0] + x];
            let old = [cell.r() as f32, cell.g() as f32, cell.b() as f32];
            *cell = pixel(mix(old, [225., 235., 255.], shine * strength));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn title_art_blends_into_the_window() {
        let img = render();
        let [w, h] = img.size;
        for x in 0..w {
            assert_eq!(img.pixels[x], pixel(BG));
            assert_eq!(img.pixels[(h - 1) * w + x], pixel(BG));
        }
        for y in 0..h {
            assert_eq!(img.pixels[y * w], pixel(BG));
            assert_eq!(img.pixels[y * w + w - 1], pixel(BG));
        }
    }
}
