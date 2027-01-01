// Optional held-key probe uses only F24 on this synthetic input, mapped to an overlay.
#include <errno.h>
#include <fcntl.h>
#include <linux/uinput.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

static void check(int result) {
    if (result < 0) {
        perror("KDM test keyboard");
        exit(1);
    }
}

int main(void) {
    int fd = open("/dev/uinput", O_WRONLY | O_CLOEXEC);
    check(fd);
    check(ioctl(fd, UI_SET_EVBIT, EV_KEY));
    for (int key = KEY_1; key <= KEY_SPACE; ++key)
        check(ioctl(fd, UI_SET_KEYBIT, key));
    check(ioctl(fd, UI_SET_KEYBIT, KEY_F24));
    struct uinput_setup keyboard = {
        .id = {.bustype = BUS_VIRTUAL, .vendor = 0x1, .product = 0x2},
        .name = "KDM isolated acceptance input"
    };
    check(ioctl(fd, UI_DEV_SETUP, &keyboard));
    check(ioctl(fd, UI_DEV_CREATE));
    char sysname[128] = {0};
    check(ioctl(fd, UI_GET_SYSNAME(sizeof sysname), sysname));
    puts(sysname);
    fflush(stdout);
    char command[256];
    while (fgets(command, sizeof command, stdin)) {
        char node[104], link[300];
        if (sscanf(command + 1, " event%100[0-9]", node) != 1 ||
            (command[0] != '+' && command[0] != '-')) return 2;
        snprintf(link, sizeof link, "/sys/devices/virtual/input/%s/event%s", sysname, node);
        check(access(link, F_OK));
        snprintf(link, sizeof link, "/dev/input/event%s", node);
        int input = open(link, O_RDONLY | O_CLOEXEC);
        check(input);
        // Only exercise the virtual device while it has an exclusive owner.
        if (ioctl(input, EVIOCGRAB, 1) != -1 || errno != EBUSY) return 3;
        close(input);
        struct input_event events[] = {
            {.type = EV_KEY, .code = KEY_F24, .value = command[0] == '+'},
            {.type = EV_SYN, .code = SYN_REPORT}
        };
        if (write(fd, events, sizeof events) != sizeof events) return 4;
    }
    check(ioctl(fd, UI_DEV_DESTROY));
    close(fd);
    return 0;
}
