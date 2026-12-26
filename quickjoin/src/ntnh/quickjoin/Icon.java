package ntnh.quickjoin;

import java.awt.image.BufferedImage;
import java.io.File;
import java.nio.ByteBuffer;
import javax.imageio.ImageIO;
import org.lwjgl.opengl.Display;

/**
 * Gives the game window NTNH's icon on modern Java. There the window belongs to a thread that only looks at its messages
 * when the game asks it to, so setting the icon from the game's own thread, as "It's the little things" does, waits
 * forever. This does it on the window's thread. On Java 8 that mod still does the job.
 */
class Icon {
    static void set(File game) {
        try {
            Class<?> main;
            try { main = Class.forName("me.eigenraven.lwjgl3ify.client.MainThreadExec"); } catch (ClassNotFoundException x) { return; }
            File f = new File(game, "config/itlt/icon.png");
            BufferedImage im = f.isFile() ? ImageIO.read(f) : null;
            if (im == null) return;
            final ByteBuffer[] icons = { sized(im, 16), sized(im, 32), sized(im, 48), sized(im, 64), sized(im, 128) };
            main.getMethod("runOnMainThread", Runnable.class).invoke(null, (Runnable) () -> Display.setIcon(icons));
            System.out.println("[NTNH Quick Join] window icon set");
        } catch (Throwable t) {
            System.out.println("[NTNH Quick Join] window icon was not set: " + t);
        }
    }

    /** Red, green, blue, alpha. Whole pixels, no smoothing: it is pixel art. */
    static ByteBuffer sized(BufferedImage im, int n) {
        ByteBuffer b = ByteBuffer.allocateDirect(n * n * 4);
        for (int y = 0; y < n; y++) for (int x = 0; x < n; x++) {
            int c = im.getRGB((2 * x + 1) * im.getWidth() / (2 * n), (2 * y + 1) * im.getHeight() / (2 * n));
            b.put((byte) (c >> 16)).put((byte) (c >> 8)).put((byte) c).put((byte) (c >>> 24));
        }
        b.flip();
        return b;
    }
}
