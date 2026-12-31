// The native Dynamic Island (island_darwin.m). Every function may be called on any thread; the work is done
// on the main one, in the order of the calls.

#include <stddef.h>

// lcxIslandStart copies the brand artwork and reports the displays, window focus and lock state.
void lcxIslandStart(const void *brand, size_t length);

// lcxIslandLook reports the displays now.
void lcxIslandLook(void);

// lcxIslandShow draws an islandView (island.go) given as JSON.
void lcxIslandShow(const char *view);

// lcxIslandStop removes the panel and every observer.
void lcxIslandStop(void);
