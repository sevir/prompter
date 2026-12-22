// Test signal source for the capture spike. Not product code.
// A pw_filter with one DSP output port and no automatic links: link it explicitly.
// Modes: "tone HZ" (steady sine) or "click SECONDS" (5 ms step, random spacing).
// For each click it reports on exit: graph cycle time (CLOCK_MONOTONIC ns),
// offset in the cycle (frames), quantum and rate.
#include <math.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <pipewire/pipewire.h>
#include <pipewire/filter.h>

#define MAXC 4096
struct ev { uint64_t nsec; uint32_t off, quantum, rate; };
static struct pw_main_loop *loop;
static struct pw_filter *filter;
static void *port;
static struct ev evs[MAXC];
static int nev;
static double hz, spacing, phase;
static long long until_next, left_on;

static void on_process(void *d, struct spa_io_position *pos) {
	uint32_t n = pos->clock.duration, rate = pos->clock.rate.denom;
	float *out = pw_filter_get_dsp_buffer(port, n);
	if (!out) return;
	for (uint32_t i = 0; i < n; i++) {
		if (hz > 0) {
			out[i] = 0.5f * sinf(phase);
			phase += 2 * M_PI * hz / rate;
			if (phase > 2 * M_PI) phase -= 2 * M_PI;
			continue;
		}
		if (until_next-- <= 0) {
			left_on = rate / 200;
			until_next = (long long)(rate * spacing * (0.75 + 0.5 * drand48()));
			if (nev < MAXC) evs[nev++] = (struct ev){ pos->clock.nsec, i, n, rate };
		}
		out[i] = left_on > 0 ? (left_on--, 0.5f) : 0.0f;
	}
}
static const struct pw_filter_events events = { PW_VERSION_FILTER_EVENTS, .process = on_process };
static void quit(void *d, int s) { pw_main_loop_quit(loop); }

int main(int argc, char **argv) {
	if (argc < 3) return 2;
	if (!strcmp(argv[1], "tone")) hz = atof(argv[2]); else spacing = atof(argv[2]);
	const char *name = argc > 3 ? argv[3] : "lab_emitter";
	until_next = 48000; srand48(7);
	pw_init(NULL, NULL);
	loop = pw_main_loop_new(NULL);
	pw_loop_add_signal(pw_main_loop_get_loop(loop), SIGTERM, quit, NULL);
	pw_loop_add_signal(pw_main_loop_get_loop(loop), SIGINT, quit, NULL);
	filter = pw_filter_new_simple(pw_main_loop_get_loop(loop), name,
		pw_properties_new(PW_KEY_NODE_NAME, name, PW_KEY_MEDIA_TYPE, "Audio",
			PW_KEY_MEDIA_CATEGORY, "Playback", PW_KEY_NODE_AUTOCONNECT, "false", NULL),
		&events, NULL);
	port = pw_filter_add_port(filter, PW_DIRECTION_OUTPUT, PW_FILTER_PORT_FLAG_MAP_BUFFERS, 0,
		pw_properties_new(PW_KEY_FORMAT_DSP, "32 bit float mono audio", PW_KEY_PORT_NAME, "out", NULL), NULL, 0);
	if (pw_filter_connect(filter, PW_FILTER_FLAG_RT_PROCESS, NULL, 0) < 0) return 1;
	pw_main_loop_run(loop);
	for (int i = 0; i < nev; i++)
		printf("%lu %u %u %u\n", evs[i].nsec, evs[i].off, evs[i].quantum, evs[i].rate);
	pw_filter_destroy(filter); pw_main_loop_destroy(loop); pw_deinit();
	return 0;
}
