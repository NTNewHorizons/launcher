package ntnh.quickjoin;

import cpw.mods.fml.common.FMLCommonHandler;
import cpw.mods.fml.common.eventhandler.SubscribeEvent;
import cpw.mods.fml.common.gameevent.TickEvent;
import java.awt.image.BufferedImage;
import java.io.BufferedOutputStream;
import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.RandomAccessFile;
import java.math.BigInteger;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collection;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.zip.CRC32;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;
import java.util.zip.ZipOutputStream;
import javax.imageio.ImageIO;
import net.minecraft.client.Minecraft;
import net.minecraft.client.renderer.OpenGlHelper;
import net.minecraft.client.renderer.RenderHelper;
import net.minecraft.client.renderer.Tessellator;
import net.minecraft.client.renderer.entity.RenderItem;
import net.minecraft.client.shader.Framebuffer;
import net.minecraft.item.Item;
import net.minecraft.item.ItemStack;
import net.minecraftforge.oredict.OreDictionary;
import org.lwjgl.BufferUtils;
import org.lwjgl.opengl.GL11;
import org.lwjgl.opengl.GL12;

/**
 * Draws every item once, the way an inventory shows it, so the launcher can show pictures next to the names. A few are
 * drawn each frame while a menu is open. They go into ntnh-icons.zip: numbered pictures, and index.txt that says which
 * item has which. It is only done again when the mods or resource packs change.
 */
public class Pictures {
    private static final int SIZE = 32, ROW = 8, EACH = ROW * ROW;

    private static class Job {
        final String key;
        final ItemStack stack;
        Job(String key, ItemStack stack) { this.key = key; this.stack = stack; }
    }

    private final File out, tmp, now;
    private final String sign;
    private final List<Job> jobs = new ArrayList<>();
    private final List<String> index = new ArrayList<>();
    private final Map<String, Integer> same = new HashMap<>();
    private final Set<Integer> bad = new HashSet<>();
    private final ExecutorService saver = Executors.newSingleThreadExecutor(r -> { Thread t = new Thread(r, "NTNH item pictures"); t.setDaemon(true); return t; });
    private final ByteBuffer pixels = BufferUtils.createByteBuffer(SIZE * SIZE * EACH * 4);
    private final RenderItem draw = new RenderItem();
    private RandomAccessFile mark;
    private ZipOutputStream zip;
    private Framebuffer to;
    private int at, failed, count;
    private long spent;
    private volatile Throwable trouble;

    static void start(File game) {
        try {
            if (!OpenGlHelper.func_148822_b()) return;
            String sign;
            try (BufferedReader r = Files.newBufferedReader(new File(game, "ntnh-names.txt").toPath(), StandardCharsets.UTF_8)) {
                sign = "1 " + Integer.toHexString((r.readLine() + Minecraft.func_71410_x().field_71474_y.field_151453_l).hashCode());
            }
            File out = new File(game, "ntnh-icons.zip");
            if (out.isFile()) try (ZipFile z = new ZipFile(out)) {
                if (sign.equals(z.getComment())) return;
            } catch (IOException x) { /* a broken one is made again */ }
            Pictures p = new Pictures(game, sign);
            if (!p.jobs.isEmpty()) FMLCommonHandler.instance().bus().register(p);
        } catch (Throwable t) {
            System.out.println("[NTNH Quick Join] item pictures were not started: " + t);
        }
    }

    private Pictures(File game, String sign) throws IOException {
        this.sign = sign;
        out = new File(game, "ntnh-icons.zip");
        tmp = new File(game, "ntnh-icons.tmp");
        now = new File(game, "ntnh-icons.now");
        for (String s : Files.readAllLines(new File(game, "ntnh-names.txt").toPath(), StandardCharsets.UTF_8)) {
            String[] p = s.split("\t");
            if (p.length < 4 || !p[0].equals("i") && !p[0].equals("h")) continue;
            Object o = Item.field_150901_e.func_82594_a(p[1]);
            if (o instanceof Item) jobs.add(new Job("i\t" + p[1] + "\t" + p[2], new ItemStack((Item) o, 1, Integer.parseInt(p[2]))));
        }
        for (String n : OreDictionary.getOreNames()) {
            List<ItemStack> of = OreDictionary.getOres(n);
            if (of.isEmpty() || of.get(0) == null || of.get(0).func_77973_b() == null) continue;
            ItemStack s = of.get(0).func_77946_l();
            if (s.func_77960_j() == OreDictionary.WILDCARD_VALUE) s.func_77964_b(0);
            jobs.add(new Job("o\t" + n, s));
        }
        try {
            Object all = Class.forName("com.hbm.inventory.fluid.Fluids").getMethod("getAll").invoke(null);
            Class<?> type = Class.forName("com.hbm.inventory.fluid.FluidType");
            java.lang.reflect.Method make = Class.forName("com.hbm.items.machine.ItemFluidIcon").getMethod("make", type, int.class);
            for (int i = 0; i < java.lang.reflect.Array.getLength(all); i++) {
                Object f = java.lang.reflect.Array.get(all, i);
                jobs.add(new Job("f\t" + type.getMethod("getName").invoke(f), (ItemStack) make.invoke(null, f, 1000)));
            }
        } catch (Throwable t) { /* no HBM, or a different one */ }
        try {
            Class<?> mat = Class.forName("com.hbm.inventory.material.NTMMaterial"), some = Class.forName("com.hbm.inventory.material.Mats$MaterialStack");
            java.lang.reflect.Method make = Class.forName("com.hbm.items.machine.ItemScraps").getMethod("create", some, boolean.class);
            for (Object m : (Collection<?>) Class.forName("com.hbm.inventory.material.Mats").getField("orderedList").get(null))
                jobs.add(new Job("m\t" + ((String[]) mat.getField("names").get(m))[0], (ItemStack) make.invoke(null, some.getConstructor(mat, int.class).newInstance(m, 72), true)));
        } catch (Throwable t) { /* same */ }

        // What was being drawn is written down first. If the game dies on it, that part is left out next time.
        mark = new RandomAccessFile(now, "rw");
        byte[] s = Arrays.copyOf(sign.getBytes(StandardCharsets.UTF_8), 16), was = new byte[16];
        if (mark.length() >= 20) {
            mark.readFully(was);
            int died = mark.readInt();
            if (Arrays.equals(s, was)) {
                while (mark.getFilePointer() + 4 <= mark.length()) bad.add(mark.readInt());
                if (died >= 0) bad.add(died);
            }
        }
        mark.setLength(0);
        mark.write(s);
        mark.writeInt(-1);
        for (int b : bad) mark.writeInt(b);
        zip = new ZipOutputStream(new BufferedOutputStream(Files.newOutputStream(tmp.toPath()), 1 << 16));
    }

    private void mark(int n) throws IOException {
        mark.seek(16);
        mark.writeInt(n);
    }

    @SubscribeEvent
    public void frame(TickEvent.RenderTickEvent e) {
        Minecraft mc = Minecraft.func_71410_x();
        if (e.phase != TickEvent.Phase.END || mc.field_71462_r == null) return;
        try {
            if (trouble != null) throw trouble;
            if (at >= jobs.size()) { end(); return; }
            int from = at, to = Math.min(at + EACH, jobs.size());
            at = to;
            if (bad.contains(from)) return;
            long t = System.nanoTime();
            mark(from);
            final int[] px = batch(mc, from, to);
            mark(-1);
            spent += System.nanoTime() - t;
            saver.execute(() -> { try { save(px, from, to); } catch (Throwable x) { trouble = x; } });
        } catch (Throwable t) {
            stop();
            System.out.println("[NTNH Quick Join] item pictures were not made: " + t);
        }
    }

    private int[] batch(Minecraft mc, int from, int end) {
        int side = SIZE * ROW, was = GL11.glGetInteger(0x8CA6); // the framebuffer in use
        if (to == null) {
            to = new Framebuffer(side, side, true);
            to.func_147604_a(0, 0, 0, 0);
        }
        GL11.glPushAttrib(GL11.GL_ALL_ATTRIB_BITS);
        GL11.glMatrixMode(GL11.GL_PROJECTION);
        GL11.glPushMatrix();
        GL11.glLoadIdentity();
        GL11.glOrtho(0, 16, 16, 0, 1000, 3000);
        GL11.glMatrixMode(GL11.GL_MODELVIEW);
        GL11.glPushMatrix();
        try {
            GL11.glColorMask(true, true, true, true);
            GL11.glDepthMask(true);
            GL11.glDisable(GL11.GL_SCISSOR_TEST);
            to.func_147614_f();
            to.func_147610_a(true);
            for (int i = from; i < end; i++) {
                int n = i - from, deep = GL11.glGetInteger(GL11.GL_MODELVIEW_STACK_DEPTH);
                GL11.glViewport(n % ROW * SIZE, n / ROW * SIZE, SIZE, SIZE);
                GL11.glPushMatrix();
                GL11.glLoadIdentity();
                GL11.glTranslatef(0, 0, -2000);
                GL11.glColorMask(true, true, true, true);
                GL11.glDepthMask(true);
                GL11.glEnable(GL11.GL_DEPTH_TEST);
                GL11.glDepthFunc(GL11.GL_LEQUAL);
                GL11.glEnable(GL11.GL_TEXTURE_2D);
                GL11.glEnable(GL11.GL_ALPHA_TEST);
                GL11.glAlphaFunc(GL11.GL_GREATER, 0.1f);
                GL11.glEnable(GL11.GL_CULL_FACE);
                GL11.glDisable(GL11.GL_BLEND);
                OpenGlHelper.func_148821_a(770, 771, 1, 771);
                GL11.glShadeModel(GL11.GL_FLAT);
                GL11.glEnable(GL12.GL_RESCALE_NORMAL);
                GL11.glColor4f(1, 1, 1, 1);
                OpenGlHelper.func_77475_a(OpenGlHelper.field_77476_b, 240, 240);
                RenderHelper.func_74520_c();
                try {
                    draw.func_82406_b(mc.field_71466_p, mc.func_110434_K(), jobs.get(i).stack, 0, 0);
                } catch (Throwable t) {
                    failed++;
                    try { Tessellator.field_78398_a.func_78381_a(); } catch (Throwable x) { /* it was not drawing */ }
                }
                RenderHelper.func_74518_a();
                GL11.glMatrixMode(GL11.GL_MODELVIEW);
                for (int d = GL11.glGetInteger(GL11.GL_MODELVIEW_STACK_DEPTH); d > deep; d--) GL11.glPopMatrix();
            }
            pixels.clear();
            GL11.glPixelStorei(GL11.GL_PACK_ALIGNMENT, 4);
            GL11.glReadPixels(0, 0, side, side, GL11.GL_RGBA, GL11.GL_UNSIGNED_BYTE, pixels);
            int[] px = new int[side * side];
            for (int i = 0; i < px.length; i++) px[i] = (pixels.get(i * 4 + 3) & 255) << 24 | (pixels.get(i * 4) & 255) << 16 | (pixels.get(i * 4 + 1) & 255) << 8 | pixels.get(i * 4 + 2) & 255;
            while (GL11.glGetError() != 0) { /* not the game's fault, so it need not hear about it */ }
            return px;
        } finally {
            OpenGlHelper.func_153171_g(OpenGlHelper.field_153198_e, was);
            GL11.glMatrixMode(GL11.GL_PROJECTION);
            GL11.glPopMatrix();
            GL11.glMatrixMode(GL11.GL_MODELVIEW);
            GL11.glPopMatrix();
            GL11.glPopAttrib();
            GL11.glColor4f(1, 1, 1, 1);
        }
    }

    private void save(int[] px, int from, int end) throws Exception {
        int side = SIZE * ROW;
        for (int i = from; i < end; i++) {
            int n = i - from, x0 = n % ROW * SIZE, y0 = n / ROW * SIZE, seen = 0;
            int[] one = new int[SIZE * SIZE];
            for (int y = 0; y < SIZE; y++) for (int x = 0; x < SIZE; x++) {
                int c = px[(y0 + SIZE - 1 - y) * side + x0 + x];
                if (c >>> 24 == 0) c = 0; else seen++;
                one[y * SIZE + x] = c;
            }
            if (seen == 0) continue;
            ByteBuffer raw = ByteBuffer.allocate(one.length * 4);
            raw.asIntBuffer().put(one);
            String key = new BigInteger(1, MessageDigest.getInstance("SHA-1").digest(raw.array())).toString(36);
            Integer have = same.get(key);
            if (have == null) {
                same.put(key, have = count++);
                BufferedImage im = new BufferedImage(SIZE, SIZE, BufferedImage.TYPE_INT_ARGB);
                im.setRGB(0, 0, SIZE, SIZE, one, 0, SIZE);
                ByteArrayOutputStream b = new ByteArrayOutputStream(1024);
                ImageIO.write(im, "png", b);
                put(have + ".png", b.toByteArray());
            }
            index.add(jobs.get(i).key + "\t" + have);
        }
    }

    private void put(String name, byte[] b) throws IOException {
        ZipEntry z = new ZipEntry(name);
        CRC32 c = new CRC32();
        c.update(b);
        z.setMethod(ZipEntry.STORED); // a PNG is packed already
        z.setSize(b.length);
        z.setCrc(c.getValue());
        zip.putNextEntry(z);
        zip.write(b);
        zip.closeEntry();
    }

    private void end() {
        FMLCommonHandler.instance().bus().unregister(this);
        to.func_147608_a();
        saver.execute(() -> {
            try {
                if (trouble != null) throw trouble;
                put("index.txt", String.join("\n", index).getBytes(StandardCharsets.UTF_8));
                zip.setComment(sign);
                zip.close();
                mark.close();
                Files.move(tmp.toPath(), out.toPath(), StandardCopyOption.REPLACE_EXISTING);
                now.delete();
                System.out.println("[NTNH Quick Join] " + index.size() + " item pictures of " + jobs.size() + " (" + count + " different, " + failed + " could not be drawn), " + spent / 1000000 + " ms of drawing");
            } catch (Throwable t) {
                System.out.println("[NTNH Quick Join] item pictures were not saved: " + t);
            }
        });
        saver.shutdown();
    }

    private void stop() {
        FMLCommonHandler.instance().bus().unregister(this);
        saver.shutdownNow();
        try { mark(-1); mark.close(); zip.close(); } catch (Throwable t) { /* nothing more to do */ }
        tmp.delete();
    }
}
