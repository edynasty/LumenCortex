// The native Dynamic Island (island_darwin.m). Every function may be called on any thread; the work is done
// on the main one, in the order of the calls.

// lcxIslandStart begins to report the displays, whether the app is in front and whether the screen is
// locked or asleep, starting with how they stand now.
void lcxIslandStart(void);

// lcxIslandLook reports the displays now.
void lcxIslandLook(void);

// lcxIslandShow draws an islandView (island.go) given as JSON.
void lcxIslandShow(const char *view);

// lcxIslandStop removes the panel and every observer.
void lcxIslandStop(void);
